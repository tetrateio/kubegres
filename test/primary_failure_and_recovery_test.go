/*
Copyright 2021 Reactive Tech Limited.
"Reactive Tech Limited" is a company located in England, United Kingdom.
https://www.reactive-tech.io

Lead Developer: Alex Arica

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package test

import (
	"log"
	"strconv"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	postgresv1 "reactive-tech.io/kubegres/api/v1"
	"reactive-tech.io/kubegres/controllers/operation"
	"reactive-tech.io/kubegres/test/resourceConfigs"
	"reactive-tech.io/kubegres/test/util"
)

var _ = Describe("Primary instances is not available, checking recovery works", Label("group:2", "failover"), func() {

	var test = PrimaryFailureAndRecoveryTest{}

	BeforeEach(func() {
		//Skip("Temporarily skipping test")

		namespace := resourceConfigs.DefaultNamespace
		test.resourceRetriever = util.CreateTestResourceRetriever(k8sClientTest, namespace)
		test.resourceCreator = util.CreateTestResourceCreator(k8sClientTest, test.resourceRetriever, namespace)
		test.resourceCreator.CreateConfigMapWithPromoteReplicaScript()
		test.connectionPrimaryDb = util.InitDbConnectionDbUtil(test.resourceCreator, resourceConfigs.KubegresResourceName, resourceConfigs.ServiceToSqlQueryPrimaryDbNodePort, true, k8sClientTest)
		test.connectionReplicaDb = util.InitDbConnectionDbUtil(test.resourceCreator, resourceConfigs.KubegresResourceName, resourceConfigs.ServiceToSqlQueryReplicaDbNodePort, false, k8sClientTest)
	})

	AfterEach(func() {
		test.resourceCreator.DeleteAllTestResources()
	})

	Context("GIVEN Kubegres with 1 primary and no replicas AND that primary is deleted while its associated PVC is still available", func() {

		It("THEN the primary should be automatically re-created and the existing PVC should be associated to the new primary", func() {

			log.Print("START OF: Test 'GIVEN Kubegres with 1 primary  and no replicas AND that primary is deleted while its associated PVC is still available'")

			test.givenNewKubegresSpecIsSetTo(1)

			test.whenKubegresIsCreated()

			test.thenPodsStatesShouldBe(1, 0)

			expectedNbreUsers := 0

			test.GivenUserAddedInPrimaryDb()
			expectedNbreUsers++

			test.GivenUserAddedInPrimaryDb()
			expectedNbreUsers++

			test.whenPrimaryIsDeleted()

			test.thenPodsStatesShouldBe(1, 0)

			test.ThenPrimaryDbContainsExpectedNbreUsers(expectedNbreUsers)

			log.Print("END OF: Test 'GIVEN Kubegres with 1 primary and no replicas AND that primary is deleted while its associated PVC is still available'")
		})
	})

	Context("GIVEN Kubegres with 1 primary and no replicas AND that primary is deleted including its associated PVC", func() {

		It("THEN the primary should be automatically re-created and a new PVC should be associated to the new primary", func() {

			log.Print("START OF: Test 'GIVEN Kubegres with 1 primary and no replicas AND that primary is deleted including its associated PVC'")

			test.givenNewKubegresSpecIsSetTo(1)

			test.whenKubegresIsCreated()

			test.thenPodsStatesShouldBe(1, 0)

			expectedNbreUsers := 0

			test.GivenUserAddedInPrimaryDb()
			expectedNbreUsers++

			test.GivenUserAddedInPrimaryDb()
			expectedNbreUsers++

			test.whenPrimaryAndItsPVCAreDeleted()

			test.thenPodsStatesShouldBe(1, 0)

			expectedNbreUsers = 0
			test.ThenPrimaryDbContainsExpectedNbreUsers(expectedNbreUsers)

			test.GivenUserAddedInPrimaryDb()
			expectedNbreUsers++

			test.ThenPrimaryDbContainsExpectedNbreUsers(expectedNbreUsers)

			log.Print("END OF: Test 'GIVEN Kubegres with 1 primary and no replicas AND that primary is deleted including its associated PVC'")
		})
	})

	// TODO (sergicastro): make this test to deploy 2 replicas once the DBConnectionUtil connects to all pods under the service
	Context("GIVEN Kubegres with 1 primary and 1 replicas AND primary is deleted", func() {

		It("THEN the failover should take place with a replica becoming primary AND a new replica created AND existing data available, twice", func() {

			log.Print("START OF: Test 'GIVEN Kubegres with 1 primary and 1 replicas AND primary is deleted'")

			test.givenNewKubegresSpecIsSetTo(2)

			test.whenKubegresIsCreated()

			test.thenPodsStatesShouldBe(1, 1)

			expectedNbreUsers := 0

			test.GivenUserAddedInPrimaryDb()
			expectedNbreUsers++

			test.GivenUserAddedInPrimaryDb()
			expectedNbreUsers++

			test.ThenPrimaryDbContainsExpectedNbreUsers(expectedNbreUsers)
			test.ThenReplicaDbContainsExpectedNbreUsers(expectedNbreUsers)

			// First failover

			test.whenPrimaryIsDeleted()

			test.thenPodsStatesShouldBe(1, 1)

			test.ThenPrimaryDbContainsExpectedNbreUsers(expectedNbreUsers)
			test.ThenReplicaDbContainsExpectedNbreUsers(expectedNbreUsers)

			test.GivenUserAddedInPrimaryDb()
			expectedNbreUsers++

			test.ThenPrimaryDbContainsExpectedNbreUsers(expectedNbreUsers)
			test.ThenReplicaDbContainsExpectedNbreUsers(expectedNbreUsers)

			// Second failover

			test.whenPrimaryIsDeleted()

			test.thenPodsStatesShouldBe(1, 1)

			test.ThenPrimaryDbContainsExpectedNbreUsers(expectedNbreUsers)
			test.ThenReplicaDbContainsExpectedNbreUsers(expectedNbreUsers)

			test.GivenUserAddedInPrimaryDb()
			expectedNbreUsers++

			test.ThenPrimaryDbContainsExpectedNbreUsers(expectedNbreUsers)
			test.ThenReplicaDbContainsExpectedNbreUsers(expectedNbreUsers)

			log.Print("END OF: Test 'GIVEN Kubegres with 1 primary and 1 replicas AND primary is deleted'")
		})

		It("THEN when Replication Slots are enabled, the failover should take place with a replica becoming primary AND a new replica created AND existing data available, twice", func() {

			// TODO(piotrkpc): Because replicas with old replication slots are not deleted in time we need to limit the number of replicas used to 1 when replication slots are enabled:
			//   https://github.com/tetrateio/tetrate/issues/26734
			log.Print("START OF: Test 'GIVEN Kubegres with 1 primary and 1 replicas with Replication Slots enabled AND primary is deleted'")

			var rs = &postgresv1.ReplicationSlots{
				Enabled: true,
			}
			test.givenNewKubegresReplicationSlotsAreSetTo(rs, 2)

			test.whenKubegresIsCreated()

			test.thenPodsStatesShouldBe(1, 1)
			expectedNbreUsers := 0

			test.GivenUserAddedInPrimaryDb()
			expectedNbreUsers++

			test.GivenUserAddedInPrimaryDb()
			expectedNbreUsers++

			test.ThenPrimaryDbContainsExpectedNbreUsers(expectedNbreUsers)
			test.ThenReplicaDbContainsExpectedNbreUsers(expectedNbreUsers)

			// First failover
			test.whenPrimaryIsDeleted()

			test.thenPodsStatesShouldBe(1, 1)

			test.ThenPrimaryDbContainsExpectedNbreUsers(expectedNbreUsers)
			test.ThenReplicaDbContainsExpectedNbreUsers(expectedNbreUsers)

			test.GivenUserAddedInPrimaryDb()
			expectedNbreUsers++

			test.ThenPrimaryDbContainsExpectedNbreUsers(expectedNbreUsers)
			test.ThenReplicaDbContainsExpectedNbreUsers(expectedNbreUsers)

			// Second failover

			test.whenPrimaryIsDeleted()

			test.thenPodsStatesShouldBe(1, 1)

			test.ThenPrimaryDbContainsExpectedNbreUsers(expectedNbreUsers)
			test.ThenReplicaDbContainsExpectedNbreUsers(expectedNbreUsers)

			test.GivenUserAddedInPrimaryDb()
			expectedNbreUsers++

			test.ThenPrimaryDbContainsExpectedNbreUsers(expectedNbreUsers)
			test.ThenReplicaDbContainsExpectedNbreUsers(expectedNbreUsers)

		})

	})

	Context("GIVEN Kubegres with 1 primary and 1 replica with Replication Slots enabled AND primary is deleted while a spec change is applied to the replica", func() {

		It("THEN the failover should take place AND the spec change should be applied to all StatefulSets AND existing data available", func() {

			log.Print("START OF: Test 'GIVEN Kubegres with 1 primary and 1 replica AND primary is deleted while a spec change is applied to the replica'")

			test.givenNewKubegresReplicationSlotsAreSetTo(&postgresv1.ReplicationSlots{Enabled: true}, 2)

			test.whenKubegresIsCreated()

			test.thenPodsStatesShouldBe(1, 1)

			expectedNbreUsers := 0

			test.GivenUserAddedInPrimaryDb()
			expectedNbreUsers++

			test.ThenReplicaDbContainsExpectedNbreUsers(expectedNbreUsers)

			// The operator updates the Replica first and keeps a blocking operation until it is done.
			// Before the fix, a failover could not start while that operation was active, and the
			// operation was only removed once the Primary was ready again: the cluster had no Primary.
			test.whenMemoryRequestIsSetInKubegres(rolloutMemoryRequest)

			test.thenSpecUpdateOfReplicaIsInProgress()

			test.whenPrimaryIsDeleted()

			test.thenPodsStatesShouldBe(1, 1)

			test.ThenPrimaryDbContainsExpectedNbreUsers(expectedNbreUsers)
			test.ThenReplicaDbContainsExpectedNbreUsers(expectedNbreUsers)

			test.thenAllStatefulSetsHaveMemoryRequest(rolloutMemoryRequest)

			test.GivenUserAddedInPrimaryDb()
			expectedNbreUsers++

			test.ThenPrimaryDbContainsExpectedNbreUsers(expectedNbreUsers)
			test.ThenReplicaDbContainsExpectedNbreUsers(expectedNbreUsers)

			log.Print("END OF: Test 'GIVEN Kubegres with 1 primary and 1 replica AND primary is deleted while a spec change is applied to the replica'")
		})

	})

	// TODO (piotrkpc): make this test to deploy 2 replicas once the DBConnectionUtil connects to all pods under the service
	Context("GIVEN Kubegres with 1 primary and 1 replicas using custom-configs map AND primary is deleted", func() {

		It("THEN the failover should take place with a replica becoming primary AND a new replica created AND existing data available, twice", func() {

			log.Print("START OF: Test 'GIVEN Kubegres with 1 primary and 1 replicas using custom-configs map AND primary is deleted'")

			test.givenNewKubegresSpecIsSetToWithCustomConfigs(2)

			test.whenKubegresIsCreated()

			test.thenPodsStatesShouldBe(1, 1)

			expectedNbreUsers := 0

			test.GivenUserAddedInPrimaryDb()
			expectedNbreUsers++

			test.GivenUserAddedInPrimaryDb()
			expectedNbreUsers++

			// First failover

			test.whenPrimaryIsDeleted()

			test.thenPodsStatesShouldBe(1, 1)

			test.ThenPrimaryDbContainsExpectedNbreUsers(expectedNbreUsers)
			test.ThenReplicaDbContainsExpectedNbreUsers(expectedNbreUsers)

			test.GivenUserAddedInPrimaryDb()
			expectedNbreUsers++

			test.ThenPrimaryDbContainsExpectedNbreUsers(expectedNbreUsers)
			test.ThenReplicaDbContainsExpectedNbreUsers(expectedNbreUsers)

			// Second failover

			test.whenPrimaryIsDeleted()

			test.thenPodsStatesShouldBe(1, 1)

			test.ThenPrimaryDbContainsExpectedNbreUsers(expectedNbreUsers)
			test.ThenReplicaDbContainsExpectedNbreUsers(expectedNbreUsers)

			test.GivenUserAddedInPrimaryDb()
			expectedNbreUsers++

			test.ThenPrimaryDbContainsExpectedNbreUsers(expectedNbreUsers)
			test.ThenReplicaDbContainsExpectedNbreUsers(expectedNbreUsers)

			log.Print("END OF: Test 'GIVEN Kubegres with 1 primary and 1 replicas using custom-configs map AND primary is deleted'")
		})

	})

})

type PrimaryFailureAndRecoveryTest struct {
	kubegresResource      *postgresv1.Kubegres
	connectionPrimaryDb   util.DbConnectionDbUtil
	connectionReplicaDb   util.DbConnectionDbUtil
	resourceCreator       util.TestResourceCreator
	resourceRetriever     util.TestResourceRetriever
	customEnvVariableName string
	customEnvVariableKey  string
}

func (r *PrimaryFailureAndRecoveryTest) givenNewKubegresSpecIsSetTo(specNbreReplicas int32) {
	r.kubegresResource = resourceConfigs.LoadKubegresYaml()
	r.kubegresResource.Spec.Replicas = &specNbreReplicas
}

func (r *PrimaryFailureAndRecoveryTest) givenNewKubegresSpecIsSetToWithCustomConfigs(specNbreReplicas int32) {
	r.kubegresResource = resourceConfigs.LoadKubegresYaml()
	r.kubegresResource.Spec.Replicas = &specNbreReplicas
	r.kubegresResource.Spec.CustomConfig = resourceConfigs.CustomConfigMapWithPromoteReplicaScriptResourceName
}

func (r *PrimaryFailureAndRecoveryTest) whenKubegresIsCreated() {
	r.resourceCreator.CreateKubegres(r.kubegresResource)
}

func (r *PrimaryFailureAndRecoveryTest) whenPrimaryIsDeleted() {
	kubegresResources, err := r.resourceRetriever.GetKubegresResources()
	if err != nil {
		Expect(err).Should(Succeed())
		return
	}

	nbreDeleted := 0
	for _, kubegresResource := range kubegresResources.Resources {
		if kubegresResource.IsPrimary {
			log.Println("Attempting to delete StatefulSet: '" + kubegresResource.StatefulSet.Name + "'")
			if !r.resourceCreator.DeleteResource(kubegresResource.StatefulSet.Resource, kubegresResource.StatefulSet.Name) {
				log.Println("Replica StatefulSet CANNOT BE deleted: '" + kubegresResource.StatefulSet.Name + "'")
			} else {
				nbreDeleted++
				time.Sleep(5 * time.Second)
			}
		}
	}

	Expect(nbreDeleted).Should(Equal(1))
}

func (r *PrimaryFailureAndRecoveryTest) whenPrimaryAndItsPVCAreDeleted() {
	kubegresResources, err := r.resourceRetriever.GetKubegresResources()
	if err != nil {
		Expect(err).Should(Succeed())
		return
	}

	nbreDeletedStafulSet := 0
	nbreDeletedPvc := 0
	for _, kubegresResource := range kubegresResources.Resources {

		if kubegresResource.IsPrimary {

			log.Println("Attempting to delete PVC: '" + kubegresResource.Pvc.Name + "'")
			log.Println("Attempting to delete StatefulSet: '" + kubegresResource.StatefulSet.Name + "'")

			isPvcDeleted := r.resourceCreator.DeleteResource(kubegresResource.Pvc.Resource, kubegresResource.Pvc.Name)
			time.Sleep(10 * time.Second)

			isPrimaryStatefulSetDeleted := r.resourceCreator.DeleteResource(kubegresResource.StatefulSet.Resource, kubegresResource.StatefulSet.Name)

			if isPvcDeleted {
				nbreDeletedPvc++
			} else {
				log.Println("Primary PVC CANNOT BE deleted: '" + kubegresResource.Pvc.Name + "'")
			}

			if isPrimaryStatefulSetDeleted {
				nbreDeletedStafulSet++
			} else {
				log.Println("Primary StatefulSet CANNOT BE deleted: '" + kubegresResource.StatefulSet.Name + "'")
			}

			time.Sleep(5 * time.Second)
		}
	}

	Expect(nbreDeletedStafulSet).Should(Equal(1))
	Expect(nbreDeletedPvc).Should(Equal(1))
}

func (r *PrimaryFailureAndRecoveryTest) wait10Seconds() bool {

	waitingAttempts := 0

	return Eventually(func() bool {
		waitingAttempts++
		return waitingAttempts == 13
	}, resourceConfigs.TestTimeout, resourceConfigs.TestRetryInterval).Should(BeTrue())
}

func (r *PrimaryFailureAndRecoveryTest) thenPodsStatesShouldBe(nbrePrimary, nbreReplicas int) bool {
	return Eventually(func() bool {

		kubegresResources, err := r.resourceRetriever.GetKubegresResources()
		if err != nil && !apierrors.IsNotFound(err) {
			log.Println("ERROR while retrieving Kubegres kubegresResources")
			return false
		}

		if kubegresResources.AreAllReady &&
			kubegresResources.NbreDeployedPrimary == nbrePrimary &&
			kubegresResources.NbreDeployedReplicas == nbreReplicas {

			time.Sleep(resourceConfigs.TestRetryInterval)
			log.Println("Deployed and Ready StatefulSets check successful")
			return true
		}

		return false

	}, resourceConfigs.TestTimeout, resourceConfigs.TestRetryInterval).Should(BeTrue())
}

func (r *PrimaryFailureAndRecoveryTest) GivenUserAddedInPrimaryDb() {
	Eventually(func() bool {
		return r.connectionPrimaryDb.InsertUser()
	}, resourceConfigs.TestTimeout, resourceConfigs.TestRetryInterval).Should(BeTrue())
}

func (r *PrimaryFailureAndRecoveryTest) ThenPrimaryDbContainsExpectedNbreUsers(expectedNbreUsers int) {
	Eventually(func() bool {

		users := r.connectionPrimaryDb.GetUsers()
		r.connectionPrimaryDb.Close()

		if len(users) != expectedNbreUsers ||
			r.connectionPrimaryDb.NbreInsertedUsers != expectedNbreUsers {
			log.Println("Primary DB does not contain the expected number of users. Expected: " + strconv.Itoa(expectedNbreUsers) + " Given: " + strconv.Itoa(len(users)))
			return false
		}

		return true

	}, resourceConfigs.TestTimeout, resourceConfigs.TestRetryInterval).Should(BeTrue())
}

func (r *PrimaryFailureAndRecoveryTest) ThenReplicaDbContainsExpectedNbreUsers(expectedNbreUsers int) {
	Eventually(func() bool {

		users := r.connectionReplicaDb.GetUsers()
		r.connectionReplicaDb.Close()

		if len(users) != expectedNbreUsers ||
			r.connectionReplicaDb.NbreInsertedUsers != expectedNbreUsers {
			log.Println("Replica DB does not contain the expected number of users: " + strconv.Itoa(expectedNbreUsers))
			return false
		}

		return true

	}, resourceConfigs.TestTimeout, resourceConfigs.TestRetryInterval).Should(BeTrue())
}

// rolloutMemoryRequest is the memory request set on the Kubegres resource to start a rolling
// update. The spec change must be one that a StatefulSet spec enforcer applies: "spec.env" is not.
var rolloutMemoryRequest = resource.MustParse("64Mi")

func (r *PrimaryFailureAndRecoveryTest) whenMemoryRequestIsSetInKubegres(memoryRequest resource.Quantity) {
	kubegres, err := r.resourceRetriever.GetKubegres()
	Expect(err).Should(Succeed())

	kubegres.Spec.Resources.Requests = core.ResourceList{core.ResourceMemory: memoryRequest}
	r.resourceCreator.UpdateResource(kubegres, "Kubegres")
}

// thenSpecUpdateOfReplicaIsInProgress waits until the operator holds a blocking operation for the
// spec update of a Replica StatefulSet.
func (r *PrimaryFailureAndRecoveryTest) thenSpecUpdateOfReplicaIsInProgress() {
	Eventually(func() bool {
		kubegres, err := r.resourceRetriever.GetKubegres()
		if err != nil {
			log.Println("Error while getting Kubegres resource : ", err)
			return false
		}

		activeOperation := kubegres.Status.BlockingOperation
		if activeOperation.OperationId != operation.OperationIdStatefulSetSpecEnforcing {
			return false
		}

		kubegresResources, err := r.resourceRetriever.GetKubegresResources()
		if err != nil {
			return false
		}

		for _, kubegresResource := range kubegresResources.Resources {
			if !kubegresResource.IsPrimary && kubegresResource.StatefulSet.Name == activeOperation.StatefulSetOperation.Name {
				log.Println("Spec update of Replica in progress: ", activeOperation.StatefulSetOperation.Name, activeOperation.StepId)
				return true
			}
		}

		return false
	}, resourceConfigs.TestTimeout, time.Second).Should(BeTrue())
}

func (r *PrimaryFailureAndRecoveryTest) thenAllStatefulSetsHaveMemoryRequest(memoryRequest resource.Quantity) {
	Eventually(func() bool {
		kubegres, err := r.resourceRetriever.GetKubegres()
		if err != nil || kubegres.Status.BlockingOperation.OperationId != "" {
			return false
		}

		kubegresResources, err := r.resourceRetriever.GetKubegresResources()
		if err != nil || !kubegresResources.AreAllReady {
			return false
		}

		for _, kubegresResource := range kubegresResources.Resources {
			if !hasMemoryRequest(kubegresResource.StatefulSet.Spec, memoryRequest) {
				log.Println("StatefulSet does not have the memory request yet: ", kubegresResource.StatefulSet.Name)
				return false
			}
		}

		return true
	}, resourceConfigs.TestTimeout, resourceConfigs.TestRetryInterval).Should(BeTrue())
}

func hasMemoryRequest(statefulSetSpec apps.StatefulSetSpec, memoryRequest resource.Quantity) bool {
	current, ok := statefulSetSpec.Template.Spec.Containers[0].Resources.Requests[core.ResourceMemory]
	return ok && current.Cmp(memoryRequest) == 0
}

func (r *PrimaryFailureAndRecoveryTest) givenNewKubegresReplicationSlotsAreSetTo(rs *postgresv1.ReplicationSlots, replicas int) {
	r.kubegresResource = resourceConfigs.LoadKubegresYaml()
	i := int32(replicas)
	r.kubegresResource.Spec.Replicas = &i
	r.kubegresResource.Spec.ReplicationSlots = *rs
}
