/*
SPDX-License-Identifier: Apache-2.0

Copyright Contributors to the Submariner project.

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

package fake_test

import (
	"errors"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/submariner-io/admiral/pkg/fake"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	k8sfake "k8s.io/client-go/kubernetes/fake"
)

var _ = Describe("FailingReactor", func() {
	var (
		client  *k8sfake.Clientset
		reactor *fake.FailingReactor
	)

	BeforeEach(func(ctx SpecContext) {
		client = k8sfake.NewClientset()
		reactor = fake.NewFailingReactor(&client.Fake)

		_, err := client.CoreV1().Pods(testNamespace).Create(ctx, &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: "test-pod"},
		}, metav1.CreateOptions{})
		Expect(err).To(Succeed())
	})

	doPatch := func(ctx SpecContext) error {
		_, err := client.CoreV1().Pods(testNamespace).Patch(ctx, "test-pod", types.MergePatchType,
			[]byte(`{"metadata":{"labels":{"foo":"bar"}}}`), metav1.PatchOptions{})

		return err
	}

	When("no failure is set for patch", func() {
		It("should let the patch through", func(ctx SpecContext) {
			Expect(doPatch(ctx)).To(Succeed())
		})
	})

	When("a failure is set for patch", func() {
		It("should return the error", func(ctx SpecContext) {
			reactor.SetFailOnPatch(errors.New("fake patch error"))
			Expect(doPatch(ctx)).To(MatchError("fake patch error"))
		})

		It("should reset the failure when reset on failure is set", func(ctx SpecContext) {
			reactor.SetResetOnFailure(true)
			reactor.SetFailOnPatch(errors.New("fake patch error"))
			Expect(doPatch(ctx)).To(HaveOccurred())
			Expect(doPatch(ctx)).To(Succeed())
		})
	})

	When("a verb without a failure setting is used", func() {
		It("should let the action through", func(ctx SpecContext) {
			Expect(client.CoreV1().Pods(testNamespace).DeleteCollection(ctx, metav1.DeleteOptions{},
				metav1.ListOptions{})).To(Succeed())
		})
	})
})
