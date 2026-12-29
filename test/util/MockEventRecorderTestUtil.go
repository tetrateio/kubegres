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
	"fmt"
	"log"
	"sync"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

type MockEventRecorderTestUtil struct {
	mu           sync.RWMutex // To ensure thread safety when accessing eventRecords
	eventRecords []EventRecord
}

type EventRecord struct {
	Eventtype string
	Reason    string
	Message   string
}

func (r *MockEventRecorderTestUtil) CheckEventExist(eventRecordToSearch EventRecord) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, eventRecord := range r.eventRecords {
		if eventRecord == eventRecordToSearch {
			return true
		}
	}
	return false
}

func (r *MockEventRecorderTestUtil) RemoveAllEvents() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.eventRecords = []EventRecord{}
}

func (r *MockEventRecorderTestUtil) Event(object runtime.Object, eventtype, reason, message string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	log.Println("Event - eventtype: '" + eventtype + "', reason: '" + reason + "', message: '" + message + "'")
	r.eventRecords = append(r.eventRecords, EventRecord{Eventtype: eventtype, Reason: reason, Message: message})
}

// Eventf formats the message with fmt.Sprintf, as the client-go recorder does.
func (r *MockEventRecorderTestUtil) Eventf(object runtime.Object, eventtype, reason, messageFmt string, args ...interface{}) {
	r.Event(object, eventtype, reason, fmt.Sprintf(messageFmt, args...))
}

func (r *MockEventRecorderTestUtil) PastEventf(object runtime.Object, timestamp metav1.Time, eventtype, reason, messageFmt string, args ...interface{}) {
	r.Eventf(object, eventtype, reason, messageFmt, args...)
}

func (r *MockEventRecorderTestUtil) AnnotatedEventf(object runtime.Object, annotations map[string]string, eventtype, reason, messageFmt string, args ...interface{}) {
	r.Eventf(object, eventtype, reason, messageFmt, args...)
}
