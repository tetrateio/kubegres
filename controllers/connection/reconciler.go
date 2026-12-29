package connection

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/record"
	apiv1 "reactive-tech.io/kubegres/api/v1"
	kubegresCtx "reactive-tech.io/kubegres/controllers/ctx"
	"reactive-tech.io/kubegres/controllers/ctx/log"
	"reactive-tech.io/kubegres/controllers/ctx/status"
	"reactive-tech.io/kubegres/controllers/states"
	"reactive-tech.io/kubegres/internal/sql"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/manager"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

var (
	_ reconcile.Reconciler = (*kubegresReconciler)(nil)
	_ reconcile.Reconciler = (*secretReconciler)(nil)
)

const (
	appliesToTLS appliesTo = iota
	appliesToPassword
	appliesToUser
	appliesToDatabase

	// connectionDetailsRetryInterval is how long to wait before retrying when the Primary's connection details
	// cannot be read yet.
	connectionDetailsRetryInterval = 5 * time.Second
)

type (
	// DBConnectionReconciler is responsible for reconciling the database connection state
	// based on the Kubegres resource and the associated secrets.
	// It manages the connections in the given connection store and updates the DSN data accordingly.
	DBConnectionReconciler struct {
		client client.Client
		logger logr.Logger

		connStore     *sql.ConnectionStore
		dsnStore      *SyncMap[sql.ConnectionID, *sql.DSNData]
		secrets       *SyncMap[types.NamespacedName, secretReference]
		eventRecorder record.EventRecorder
	}

	kubegresReconciler struct {
		*DBConnectionReconciler
		logger logr.Logger
	}

	secretReconciler struct {
		*DBConnectionReconciler
		logger logr.Logger
	}

	secretReference struct {
		connID    sql.ConnectionID
		appliesTo appliesTo
		key       string
	}
	appliesTo int
)

// NewDBConnectionReconciler is a constructor.
func NewDBConnectionReconciler(c client.Client, logger logr.Logger, connStore *sql.ConnectionStore, recorder record.EventRecorder) *DBConnectionReconciler {
	return &DBConnectionReconciler{
		client:        c,
		logger:        logger.WithName("DBConnectionReconciler"),
		connStore:     connStore,
		dsnStore:      NewSyncMap[sql.ConnectionID, *sql.DSNData](),
		secrets:       NewSyncMap[types.NamespacedName, secretReference](),
		eventRecorder: recorder,
	}
}

func (r *DBConnectionReconciler) SetupWithManager(mgr manager.Manager) error {
	return errors.Join(
		ctrl.NewControllerManagedBy(mgr).
			Named("kubegres-db-connection").
			For(&apiv1.Kubegres{}, builder.WithPredicates(predicate.GenerationChangedPredicate{})).
			Complete(kubegresReconciler{
				DBConnectionReconciler: r,
				logger:                 r.logger.WithName("kubegres"),
			}),

		ctrl.NewControllerManagedBy(mgr).
			For(&corev1.Secret{}, builder.WithPredicates(TLSSecretNamePredicate(r.secrets), predicate.GenerationChangedPredicate{})).
			Complete(secretReconciler{
				DBConnectionReconciler: r,
				logger:                 r.logger.WithName("secret"),
			}),
	)
}

func (r kubegresReconciler) Reconcile(ctx context.Context, request reconcile.Request) (reconcile.Result, error) {
	namespacedName := request.NamespacedName
	kubegres := &apiv1.Kubegres{}
	err := r.get(ctx, request.NamespacedName, kubegres)
	if k8serrors.IsNotFound(err) {
		return reconcile.Result{}, nil
	}

	if err != nil {
		r.logger.Error(err, "Error retrieving Kubegres resource.", "name", namespacedName)
		return reconcile.Result{}, err
	}

	connID := toConnectionID(namespacedName)

	dsnData, ok := r.dsnStore.Get(connID)
	if !ok {
		dsnData = sql.NewDSNData()
		r.dsnStore.Set(connID, dsnData)
		r.logger.Info("New DSN data created.", "connectionID", connID)
	}

	dbConn, ok := r.connStore.Get(connID)
	if !ok {
		dbConn, err = sql.NewDynamicDSNConnection(dsnData)
		if err != nil {
			r.logger.Error(err, "Failed to create new DB connection.", "connectionID", connID)
			return reconcile.Result{Requeue: true, RequeueAfter: time.Second * 15}, err
		}

		r.connStore.Set(connID, dbConn)
		r.logger.Info("New DB connection created.", "connectionID", connID)
	}

	// TODO(piotrkpc): This is wrong and needs to use KubegresContext or States to load primary database location.
	//   the only time we should look in env vars for host/port is when running a standby.
	secretRef, err := updateDSNData(ctx, r.client, r.logger, r.eventRecorder, dsnData, kubegres)
	if err != nil {
		// Usually the Primary is not deployed yet, as happens right after the Kubegres resource is created.
		// This reconciler only runs again when the spec changes, so without a retry the connection would keep
		// its defaults (localhost, no credentials, no TLS) and every query through it, including the failover
		// checks on the Replicas, would fail.
		r.logger.Info("Primary connection details are not available yet, retrying.", "connectionID", connID, "reason", err.Error())
		return reconcile.Result{RequeueAfter: connectionDetailsRetryInterval}, nil
	}
	for k, v := range secretRef {
		// first register the secret reference so the secret reconciler can find it
		r.secrets.Set(k, v)

		secret := &corev1.Secret{}
		err := r.get(ctx, k, secret)
		if k8serrors.IsNotFound(err) {
			r.logger.Info("Secret not found, skipping update", "connectionID", connID, "secret", k)
			continue
		}
		if updateDSNDataFromSecret(dsnData, secret, v) {
			r.logger.Info("Updated DSN data from secret", "connectionID", connID, "secret", k, "dsnData", dsnData)
		}
	}
	r.logger.Info("Updated DB connection.", "connectionID", connID, "dsn", dsnData)

	return reconcile.Result{}, nil
}

func (r secretReconciler) Reconcile(ctx context.Context, request reconcile.Request) (reconcile.Result, error) {
	secretNamespacedName := request.NamespacedName
	secretRef, ok := r.secrets.Get(secretNamespacedName)
	if !ok {
		r.logger.Info("Secret not registered, skipping reconciliation", "secret", secretNamespacedName)
		return reconcile.Result{}, nil
	}

	secret := &corev1.Secret{}
	err := r.get(ctx, request.NamespacedName, secret)
	if k8serrors.IsNotFound(err) {
		return reconcile.Result{}, nil
	}

	if err != nil {
		r.logger.Error(err, "Error retrieving Secret.", "name", secretNamespacedName)
		return reconcile.Result{}, err
	}

	connID := secretRef.connID
	dsnData, ok := r.dsnStore.Get(connID)
	if !ok {
		r.logger.Info("No existing DSN data found, skipping secret reconciliation", "connectionID", connID)
		return reconcile.Result{}, nil
	}

	if updateDSNDataFromSecret(dsnData, secret, secretRef) {
		r.logger.Info("Updated DSN data from secret", "connectionID", connID, "dsnData", dsnData)
	}

	return reconcile.Result{}, nil
}

func updateDSNDataFromSecret(dsnData *sql.DSNData, secret *corev1.Secret, secretRef secretReference) bool {
	readKey := func(key string) string {
		value, ok := secret.StringData[key]
		if !ok {
			value = string(secret.Data[key])
		}
		return value
	}

	switch secretRef.appliesTo {
	case appliesToTLS:
	// TODO (sergicastro): save files
	case appliesToDatabase:
		dsnData.Apply(func(d *sql.DSNData) { d.Database = readKey(secretRef.key) })
	case appliesToUser:
		dsnData.Apply(func(d *sql.DSNData) { d.Username = readKey(secretRef.key) })
	case appliesToPassword:
		dsnData.Apply(func(d *sql.DSNData) { d.Password = readKey(secretRef.key) })
	default:
		return false
	}

	return true
}

var (
	// This block contains the environment variable names that are used to configure the PostgreSQL connection.
	// These are going to be looked up in the environment variables of the Kubegres resource spec.
	// https://www.postgresql.org/docs/current/libpq-envars.html

	databaseEnvVars = []string{"DB_NAME", "PGDATABASE", "POSTGRES_DATABASE"}
	usernameEnvVars = []string{"DB_USER", "PGUSER", "POSTGRES_USER"}
	passwordEnvVars = []string{"DB_PASSWORD", "PGPASSWORD", "POSTGRES_PASSWORD"}
)

func updateDSNData(ctx context.Context, k8sClient client.Client, logger logr.Logger, recorder record.EventRecorder, dsnData *sql.DSNData, kubegres *apiv1.Kubegres) (map[types.NamespacedName]secretReference, error) {
	connID := toConnectionID(types.NamespacedName{
		Namespace: kubegres.Namespace,
		Name:      kubegres.Name,
	})

	wrappedLogger := log.LogWrapper{Kubegres: kubegres, Logger: logger, Recorder: recorder}

	kubegresContext := kubegresCtx.KubegresContext{
		Kubegres:        kubegres,
		Ctx:             ctx,
		Client:          k8sClient,
		Log:             wrappedLogger,
		ConnectionStore: nil,
		Status: &status.KubegresStatusWrapper{
			Kubegres: kubegres,
			Ctx:      ctx,
			Client:   k8sClient,
			Log:      wrappedLogger,
		},
	}
	var svcName, port string
	var err error
	testHost, foundTestHost := os.LookupEnv("TEST_PRIMARY_HOSTNAME")
	testPort, foundTestPort := os.LookupEnv("TEST_PRIMARY_PORT")

	// TODO(piotrkpc): refactor this
	if foundTestPort && foundTestHost {
		svcName = testHost
		port = testPort
	} else {
		var resourcesStates states.ResourcesStates
		resourcesStates, err = states.LoadResourcesStates(kubegresContext)
		if err != nil {
			wrappedLogger.Error(err, "Failed to load resources states", "connectionID", connID)
			return nil, fmt.Errorf("load resources states: %w", err)
		}
		var aPort int32
		svcName, aPort, err = resourcesStates.PrimaryConnectionDetails()
		if err != nil {
			wrappedLogger.Error(err, "Failed to get primary connection details", "connectionID", connID)
			return nil, fmt.Errorf("get primary connection details: %w", err)
		}
		port = strconv.Itoa(int(aPort))
	}

	if svcName == "" || port == "" {
		wrappedLogger.Error(err, "Failed to get primary connection details", "connectionID", connID, "svcName", svcName, "port", port)
		return nil, fmt.Errorf("get primary connection details: %w", err)
	}
	dsnData.Apply(func(d *sql.DSNData) {
		d.Host = svcName
		d.Port = port
	})

	secretRef := make(map[types.NamespacedName]secretReference)

	if dbNameEV, ok := findEnvVar(kubegres.Spec.Env, databaseEnvVars...); ok {
		if dbNameEV.Value != "" {
			dsnData.Apply(func(d *sql.DSNData) { d.Database = dbNameEV.Value })
		} else if k, v, ok := secretRefFromEnvVar(dbNameEV, connID, kubegres, appliesToDatabase); ok {
			secretRef[k] = v
		}
	}

	if usernameEV, ok := findEnvVar(kubegres.Spec.Env, usernameEnvVars...); ok {
		if usernameEV.Value != "" {
			dsnData.Apply(func(d *sql.DSNData) { d.Username = usernameEV.Value })
		} else if k, v, ok := secretRefFromEnvVar(usernameEV, connID, kubegres, appliesToUser); ok {
			secretRef[k] = v
		}
	}

	if passwordEV, ok := findEnvVar(kubegres.Spec.Env, passwordEnvVars...); ok {
		if passwordEV.Value != "" {
			dsnData.Apply(func(d *sql.DSNData) { d.Password = passwordEV.Value })
		} else if k, v, ok := secretRefFromEnvVar(passwordEV, connID, kubegres, appliesToPassword); ok {
			secretRef[k] = v
		}
	}

	if tls := kubegres.Spec.TLS; tls.SecretName != "" {

		secretRef[types.NamespacedName{
			Namespace: kubegres.Namespace,
			Name:      tls.SecretName,
		}] = secretReference{
			connID:    connID,
			appliesTo: appliesToTLS,
			key:       "",
		}

		dsnData.Apply(func(d *sql.DSNData) {
			if tls.SSLMode != "" {
				d.SSLMode = tls.SSLMode
			}

			d.RootCertPath = tls.RootCertPath
			d.ClientCertPath = tls.ClientCertPath
			d.ClientKeyPath = tls.ClientKeyPath
		})
	}

	return secretRef, nil
}

func secretRefFromEnvVar(ev corev1.EnvVar, connID sql.ConnectionID, kubegres *apiv1.Kubegres, appliesTo appliesTo) (types.NamespacedName, secretReference, bool) {
	if ev.ValueFrom.SecretKeyRef == nil {
		return types.NamespacedName{}, secretReference{}, false
	}

	return types.NamespacedName{
			Namespace: kubegres.Namespace,
			Name:      ev.ValueFrom.SecretKeyRef.Name,
		}, secretReference{
			connID:    connID,
			appliesTo: appliesTo,
			key:       ev.ValueFrom.SecretKeyRef.Key,
		},
		true
}

func findEnvVar(env []corev1.EnvVar, wantFirstOf ...string) (corev1.EnvVar, bool) {
	for _, e := range env {
		for _, want := range wantFirstOf {
			if e.Name == want {
				return e, true
			}
		}
	}
	return corev1.EnvVar{}, false
}

func (r *DBConnectionReconciler) get(ctx context.Context, key client.ObjectKey, obj client.Object) error {
	if err := r.client.Get(ctx, key, obj); err != nil {
		return err
	}
	return nil
}

func TLSSecretNamePredicate(secretMap *SyncMap[types.NamespacedName, secretReference]) predicate.Predicate {
	return predicate.NewPredicateFuncs(func(object client.Object) bool {
		if secretMap == nil {
			return false
		}

		secret, ok := object.(*corev1.Secret)
		if !ok {
			return false
		}

		secretNames, _ := secretMap.KeysAndValues()
		for _, s := range secretNames {
			if s.Name == secret.Name && s.Namespace == secret.Namespace {
				return true
			}
		}

		return false
	})
}

func toConnectionID(namespacedName types.NamespacedName) sql.ConnectionID {
	return sql.ConnectionID{
		Namespace: namespacedName.Namespace,
		Name:      namespacedName.Name,
	}
}
