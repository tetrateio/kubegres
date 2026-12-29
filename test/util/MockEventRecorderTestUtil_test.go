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

package util

import (
	"errors"
	"testing"

	"github.com/go-logr/logr"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	postgresv1 "reactive-tech.io/kubegres/api/v1"
	log2 "reactive-tech.io/kubegres/controllers/ctx/log"
)

func TestMockEventRecorderFormatsMessages(t *testing.T) {
	recorder := &MockEventRecorderTestUtil{}
	kubegres := &postgresv1.Kubegres{}

	recorder.Event(kubegres, v1.EventTypeNormal, "Plain", "100% done")
	recorder.Eventf(kubegres, v1.EventTypeNormal, "Formatted", "%s has %d replicas", "db", 3)
	recorder.PastEventf(kubegres, metav1.Now(), v1.EventTypeNormal, "Past", "%s", "past")
	recorder.AnnotatedEventf(kubegres, nil, v1.EventTypeNormal, "Annotated", "%s", "annotated")

	assertEventExists(t, recorder, v1.EventTypeNormal, "Plain", "100% done")
	assertEventExists(t, recorder, v1.EventTypeNormal, "Formatted", "db has 3 replicas")
	assertEventExists(t, recorder, v1.EventTypeNormal, "Past", "past")
	assertEventExists(t, recorder, v1.EventTypeNormal, "Annotated", "annotated")
}

func TestMockEventRecorderWithLogWrapper(t *testing.T) {
	recorder := &MockEventRecorderTestUtil{}
	logWrapper := log2.LogWrapper{Kubegres: &postgresv1.Kubegres{}, Logger: logr.Discard(), Recorder: recorder}

	logWrapper.InfoEvent("DefaultSpecValue", "A default value was set.", "New value", 5432)
	logWrapper.ErrorEvent("SpecCheckErr", errors.New("not found"), "Invalid spec.")

	assertEventExists(t, recorder, v1.EventTypeNormal, "DefaultSpecValue", "A default value was set. 'New value': 5432")
	assertEventExists(t, recorder, v1.EventTypeWarning, "SpecCheckErr", "Invalid spec. - not found")
}

func assertEventExists(t *testing.T, recorder *MockEventRecorderTestUtil, eventType, reason, message string) {
	t.Helper()
	if !recorder.CheckEventExist(EventRecord{Eventtype: eventType, Reason: reason, Message: message}) {
		t.Errorf("event %s/%s %q was not recorded, got: %+v", eventType, reason, message, recorder.eventRecords)
	}
}
