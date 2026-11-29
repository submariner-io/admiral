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

package federate_test

import (
	"context"
	"errors"
	"strconv"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/submariner-io/admiral/pkg/fake"
	"github.com/submariner-io/admiral/pkg/federate"
	"github.com/submariner-io/admiral/pkg/log"
	"github.com/submariner-io/admiral/pkg/resource"
	"github.com/submariner-io/admiral/pkg/syncer/test"
	assert "github.com/submariner-io/admiral/pkg/test"
	"github.com/submariner-io/admiral/pkg/util"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/scheme"
)

const GenerateNamePrefix = "prefix-"

var (
	_ = Describe("CreateOrUpdate Federator", testCreateOrUpdateFederator)
	_ = Describe("Create Federator", testCreateFederator)
	_ = Describe("Update Federator", testUpdateFederator)
	_ = Describe("Update Status Federator", testUpdateStatusFederator)
	_ = Describe("Federator Delete", testDelete)
	_ = Describe("FederatorFuncs", testFederatorFuncs)
	_ = Describe("Noop Federator", testNoopFederator)
	_ = Describe("Composite Federator", testCompositeFederator)
)

func testCreateOrUpdateFederator() {
	var (
		f federate.FederatorExt
		t *testDriver
	)

	BeforeEach(func() {
		t = newTestDriver()
	})

	JustBeforeEach(func() {
		f = federate.NewCreateOrUpdateFederator(federate.CreateOrUpdateOptions{
			Client:             t.dynClient,
			RestMapper:         t.restMapper,
			TargetNamespace:    t.federatorNamespace,
			KeepMetadataFields: t.keepMetadataFields,
			LocalClusterID:     t.localClusterID,
			IdentifyingLabels:  t.identifyingLabels,
		})

		f.LogEvents("test")
		f.SetMaxVerbosity(log.TRACE)
	})

	When("the resource does not already exist in the datastore", func() {
		Context("and a local cluster ID is specified", func() {
			It("should create the resource with the cluster ID label", func(ctx SpecContext) {
				Expect(f.Distribute(ctx, t.resource)).To(Succeed())
				t.verifyResource(ctx)
			})
		})

		Context("and a local cluster ID is not specified", func() {
			BeforeEach(func() {
				t.localClusterID = ""
			})

			It("should create the resource without the cluster ID label", func(ctx SpecContext) {
				Expect(f.Distribute(ctx, t.resource)).To(Succeed())
				t.verifyResource(ctx)
			})
		})

		Context("and the resource contains Status data", func() {
			BeforeEach(func() {
				t.resource.Status = corev1.PodStatus{
					Phase:   "PodRunning",
					Message: "Pod is running",
				}
			})

			It("should create the resource with the Status data", func(ctx SpecContext) {
				Expect(f.Distribute(ctx, t.resource)).To(Succeed())
				t.verifyResource(ctx)
			})
		})

		Context("and the resource contains OwnerReferences", func() {
			BeforeEach(func() {
				t.keepMetadataFields = []string{"ownerReferences"}
				t.resource.OwnerReferences = []metav1.OwnerReference{
					{
						Kind: "DaemonSet",
						Name: "foo",
					},
				}
			})

			It("should create the resource with the OwnerReferences", func(ctx SpecContext) {
				Expect(f.Distribute(ctx, t.resource)).To(Succeed())
				t.verifyResource(ctx)
			})
		})

		Context("and create fails", func() {
			BeforeEach(func() {
				fake.FailOnAction(&t.dynClient.Fake, "pods", "create", apierrors.NewServiceUnavailable("fake"), false)
			})

			It("should return an error", func(ctx SpecContext) {
				Expect(f.Distribute(ctx, t.resource)).ToNot(Succeed())
			})
		})

		Context("and create returns AlreadyExists error due to a simulated out-of-band create", func() {
			BeforeEach(func(ctx context.Context) {
				t.resource.SetNamespace(t.targetNamespace)
				test.CreateResource(ctx, t.resourceClient, t.resource)
				t.resource = test.NewPodWithImage(test.LocalNamespace, "apache")

				fake.FailOnAction(&t.dynClient.Fake, "pods", "get",
					apierrors.NewNotFound(schema.GroupResource{}, t.resource.GetName()), true)
				fake.FailOnAction(&t.dynClient.Fake, "pods", "create", apierrors.NewAlreadyExists(schema.GroupResource{},
					t.resource.GetName()), true)
			})

			It("should update the resource", func(ctx SpecContext) {
				Expect(f.Distribute(ctx, t.resource)).To(Succeed())
				t.verifyResource(ctx)
			})
		})
	})

	When("the resource already exists in the datastore", func() {
		BeforeEach(func(ctx context.Context) {
			t.resource.SetNamespace(t.targetNamespace)
			test.CreateResource(ctx, t.resourceClient, t.resource)
			t.resource = test.NewPodWithImage(test.LocalNamespace, "apache")
		})

		It("should update the resource", func(ctx SpecContext) {
			Expect(f.Distribute(ctx, t.resource)).To(Succeed())
			t.verifyResource(ctx)
		})

		Context("and update initially fails due to conflict", func() {
			BeforeEach(func() {
				fake.FailOnAction(&t.dynClient.Fake, "pods", "update",
					apierrors.NewConflict(schema.GroupResource{}, "", errors.New("fake")), true)
			})

			It("should retry until it succeeds", func(ctx SpecContext) {
				Expect(f.Distribute(ctx, t.resource)).To(Succeed())
				t.verifyResource(ctx)
			})
		})

		Context("and update fails not due to conflict", func() {
			BeforeEach(func() {
				fake.FailOnAction(&t.dynClient.Fake, "pods", "update", apierrors.NewServiceUnavailable("fake"), false)
			})

			It("should return an error", func(ctx SpecContext) {
				Expect(f.Distribute(ctx, t.resource)).ToNot(Succeed())
			})
		})
	})

	When("the resource specifies the GenerateName field", func() {
		BeforeEach(func() {
			t.setIdentifyingLabels()

			t.resource.Name = ""
			t.resource.GenerateName = GenerateNamePrefix
		})

		It("should create and update the resource", func(ctx SpecContext) {
			Expect(f.Distribute(ctx, t.resource)).To(Succeed())

			list, err := t.resourceClient.List(ctx, metav1.ListOptions{})
			Expect(err).NotTo(HaveOccurred())
			Expect(list.Items).To(HaveLen(1))

			t.resource.Name = list.Items[0].GetName()
			t.verifyResource(ctx)

			_, err = t.resourceClient.Create(ctx, resource.MustToUnstructured(&corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{
					Name: "another-pod",
				},
			}), metav1.CreateOptions{})
			Expect(err).NotTo(HaveOccurred())

			labels := t.resource.Labels
			t.resource = test.NewPodWithImage(test.LocalNamespace, "apache")
			t.resource.Name = ""
			t.resource.GenerateName = GenerateNamePrefix
			t.resource.Labels = labels

			Expect(f.Distribute(ctx, t.resource)).To(Succeed())

			t.resource.Name = list.Items[0].GetName()
			t.verifyResource(ctx)
		})
	})

	When("retrieval to find an existing resource in the datastore fails", func() {
		BeforeEach(func() {
			fake.FailOnAction(&t.dynClient.Fake, "pods", "get", apierrors.NewServiceUnavailable("fake"), false)
		})

		It("should return an error", func(ctx SpecContext) {
			Expect(f.Distribute(ctx, t.resource)).ToNot(Succeed())
		})
	})

	When("no target namespace is specified", func() {
		BeforeEach(func() {
			t.federatorNamespace = corev1.NamespaceAll
			t.resource.SetNamespace(t.targetNamespace)
		})

		It("should create the resource in the source namespace", func(ctx SpecContext) {
			Expect(f.Distribute(ctx, t.resource)).To(Succeed())
			t.verifyResource(ctx)
		})
	})
}

func testCreateFederator() {
	var (
		f federate.FederatorExt
		t *testDriver
	)

	BeforeEach(func() {
		t = newTestDriver()
		t.localClusterID = ""
	})

	JustBeforeEach(func() {
		f = federate.NewCreateFederator(t.dynClient, t.restMapper, t.federatorNamespace)
		f.LogEvents("test")
	})

	When("the resource does not already exist in the datastore", func() {
		It("create the resource", func(ctx SpecContext) {
			Expect(f.Distribute(ctx, t.resource)).To(Succeed())
			t.verifyResource(ctx)
		})

		Context("and create fails", func() {
			BeforeEach(func() {
				fake.FailOnAction(&t.dynClient.Fake, "pods", "create", apierrors.NewServiceUnavailable("fake"), false)
			})

			It("should return an error", func(ctx SpecContext) {
				Expect(f.Distribute(ctx, t.resource)).ToNot(Succeed())
			})
		})
	})

	When("the resource already exists in the datastore", func() {
		BeforeEach(func(ctx context.Context) {
			t.resource.SetNamespace(t.targetNamespace)
			test.CreateResource(ctx, t.resourceClient, t.resource)
		})

		It("should succeed and not update the resource", func(ctx SpecContext) {
			Expect(f.Distribute(ctx, test.NewPodWithImage(test.LocalNamespace, "apache"))).To(Succeed())
			assert.EnsureNoActionsForResource(&t.dynClient.Fake, "pods", "update")
		})
	})
}

func testUpdateFederator() {
	var (
		f federate.Federator
		t *testDriver
	)

	BeforeEach(func() {
		t = newTestDriver()
		t.localClusterID = ""
	})

	JustBeforeEach(func() {
		f = federate.NewUpdateFederator(t.dynClient, t.restMapper, t.federatorNamespace, util.CopyImmutableMetadata)
	})

	When("the resource exists in the datastore", func() {
		BeforeEach(func(ctx context.Context) {
			t.resource.SetNamespace(t.targetNamespace)
			test.CreateResource(ctx, t.resourceClient, t.resource)
			t.resource = test.NewPodWithImage(test.LocalNamespace, "apache")
			t.resource.Labels["newLabel"] = "xyz"
			t.resource.Annotations["newAnnotation"] = "abc"
		})

		It("should update the resource", func(ctx SpecContext) {
			Expect(f.Distribute(ctx, t.resource)).To(Succeed())
			t.verifyResource(ctx)
		})

		Context("and update initially fails due to conflict", func() {
			BeforeEach(func() {
				fake.FailOnAction(&t.dynClient.Fake, "pods", "update", apierrors.NewConflict(schema.GroupResource{}, "",
					errors.New("fake")), true)
			})

			It("should retry until it succeeds", func(ctx SpecContext) {
				Expect(f.Distribute(ctx, t.resource)).To(Succeed())
				t.verifyResource(ctx)
			})

			Context("and retrieval to find the existing resource fails", func() {
				BeforeEach(func() {
					fake.FailOnAction(&t.dynClient.Fake, "pods", "get", apierrors.NewServiceUnavailable("fake"), false)
				})

				It("should return an error", func(ctx SpecContext) {
					Expect(f.Distribute(ctx, t.resource)).ToNot(Succeed())
				})
			})
		})

		Context("and update fails not due to conflict", func() {
			BeforeEach(func() {
				fake.FailOnAction(&t.dynClient.Fake, "pods", "update", apierrors.NewServiceUnavailable("fake"), false)
			})

			It("should return an error", func(ctx SpecContext) {
				Expect(f.Distribute(ctx, t.resource)).ToNot(Succeed())
			})
		})
	})

	When("the resource does not exist in the datastore", func() {
		It("should succeed", func(ctx SpecContext) {
			Expect(f.Distribute(ctx, t.resource)).To(Succeed())
		})
	})
}

func testUpdateStatusFederator() {
	var (
		f federate.Federator
		t *testDriver
	)

	BeforeEach(func() {
		t = newTestDriver()
		t.localClusterID = ""
	})

	JustBeforeEach(func(ctx context.Context) {
		t.resource.SetNamespace(t.targetNamespace)
		test.CreateResource(ctx, t.resourceClient, t.resource)

		f = federate.NewUpdateStatusFederator(t.dynClient, t.restMapper, t.federatorNamespace)
	})

	When("no previous status is present", func() {
		It("should add the new status", func(ctx SpecContext) {
			t.resource.Status = corev1.PodStatus{
				Phase: corev1.PodRunning,
				PodIP: "1.2.3.4",
				ContainerStatuses: []corev1.ContainerStatus{
					{
						Name:  "foo",
						Ready: true,
					},
				},
			}

			Expect(f.Distribute(ctx, t.resource)).To(Succeed())
			t.verifyResource(ctx)
		})
	})

	When("a previous status is present", func() {
		BeforeEach(func() {
			t.resource.Status = corev1.PodStatus{
				Phase: corev1.PodPending,
			}
		})

		It("should replace it", func(ctx SpecContext) {
			t.resource.Status = corev1.PodStatus{
				Phase: corev1.PodRunning,
				PodIP: "1.2.3.4",
			}

			Expect(f.Distribute(ctx, t.resource)).To(Succeed())
			t.verifyResource(ctx)
		})
	})

	When("some other fields have changed", func() {
		BeforeEach(func() {
			t.resource.Spec.NodeName = "raiders"
		})

		It("should not update them", func(ctx SpecContext) {
			t.resource.Status = corev1.PodStatus{
				Phase: corev1.PodRunning,
			}

			prev := t.resource.DeepCopy()

			t.resource.Spec.NodeName = "redsox"
			t.resource.Annotations = map[string]string{"key1": "abc"}
			t.resource.Labels = map[string]string{"key2": "def"}

			Expect(f.Distribute(ctx, t.resource)).To(Succeed())

			t.resource = prev

			t.verifyResource(ctx)
		})
	})
}

func testDelete() {
	var (
		f federate.FederatorExt
		t *testDriver
	)

	BeforeEach(func() {
		t = newTestDriver()
	})

	JustBeforeEach(func() {
		f = federate.NewCreateOrUpdateFederator(federate.CreateOrUpdateOptions{
			Client:            t.dynClient,
			RestMapper:        t.restMapper,
			TargetNamespace:   t.federatorNamespace,
			IdentifyingLabels: t.identifyingLabels,
		})

		f.LogEvents("test")
	})

	When("the resource exists in the datastore", func() {
		JustBeforeEach(func(ctx context.Context) {
			existing := t.resource.DeepCopy()
			existing.SetNamespace(t.targetNamespace)
			test.CreateResource(ctx, t.resourceClient, existing)
		})

		It("should delete the resource", func(ctx SpecContext) {
			Expect(f.Delete(ctx, t.resource)).To(Succeed())

			_, err := test.GetResourceAndError(ctx, t.resourceClient, t.resource)
			Expect(apierrors.IsNotFound(err)).To(BeTrue())
		})

		Context("and delete fails", func() {
			BeforeEach(func() {
				fake.FailOnAction(&t.dynClient.Fake, "pods", "delete", apierrors.NewServiceUnavailable("fake"), false)
			})

			It("should return an error", func(ctx SpecContext) {
				Expect(f.Delete(ctx, t.resource)).ToNot(Succeed())
			})
		})

		Context("and no target namespace is specified", func() {
			BeforeEach(func() {
				t.federatorNamespace = corev1.NamespaceAll
				t.resource.SetNamespace(t.targetNamespace)
			})

			It("should delete the resource from the source namespace", func(ctx SpecContext) {
				Expect(f.Delete(ctx, t.resource)).To(Succeed())

				_, err := test.GetResourceAndError(ctx, t.resourceClient, t.resource)
				Expect(apierrors.IsNotFound(err)).To(BeTrue())
			})
		})

		Context("and identifying labels are specified", func() {
			BeforeEach(func() {
				t.setIdentifyingLabels()

				t.resource.GenerateName = GenerateNamePrefix
			})

			JustBeforeEach(func(ctx context.Context) {
				test.CreateResource(ctx, t.resourceClient, &corev1.Pod{
					ObjectMeta: metav1.ObjectMeta{
						GenerateName: "other-",
						Labels:       t.resource.Labels,
					},
				})

				t.resource.Name = ""
			})

			It("should delete the resource", func(ctx SpecContext) {
				Expect(f.Delete(ctx, t.resource)).To(Succeed())

				_, err := test.GetResourceAndError(ctx, t.resourceClient, t.resource)
				Expect(apierrors.IsNotFound(err)).To(BeTrue())
			})

			Context("but another resource also exists with same labels and GenerateName", func() {
				JustBeforeEach(func(ctx context.Context) {
					test.CreateResource(ctx, t.resourceClient, &corev1.Pod{
						ObjectMeta: metav1.ObjectMeta{
							GenerateName: GenerateNamePrefix,
							Labels:       t.resource.Labels,
						},
					})
				})

				It("should fail", func(ctx SpecContext) {
					err := f.Delete(ctx, t.resource)
					Expect(err).NotTo(Succeed())
					Expect(apierrors.IsNotFound(f.Delete(ctx, t.resource))).To(BeFalse())
				})
			})
		})
	})

	When("the resource does not exist in the datastore", func() {
		It("should return NotFound error", func(ctx SpecContext) {
			Expect(apierrors.IsNotFound(f.Delete(ctx, t.resource))).To(BeTrue())
		})

		Context("and identifying labels are specified", func() {
			BeforeEach(func() {
				t.setIdentifyingLabels()
			})

			It("should return NotFound error", func(ctx SpecContext) {
				t.resource.Name = ""
				t.resource.GenerateName = GenerateNamePrefix

				Expect(apierrors.IsNotFound(f.Delete(ctx, t.resource))).To(BeTrue())
				assert.EnsureNoActionsForResource(&t.dynClient.Fake, "pods", "delete")
			})
		})
	})
}

func testFederatorFuncs() {
	var t *testDriver

	BeforeEach(func() {
		t = newTestDriver()
	})

	It("should invoke the proxied functions", func(ctx SpecContext) {
		f := federate.NewCreateOrUpdateFederator(federate.CreateOrUpdateOptions{
			Client:          t.dynClient,
			RestMapper:      t.restMapper,
			TargetNamespace: t.federatorNamespace,
		})

		funcs := federate.FederatorFuncs{
			DistributeFunc: f.Distribute,
			DeleteFunc:     f.Delete,
		}

		Expect(funcs.Distribute(ctx, t.resource)).To(Succeed())
		test.GetResource(ctx, t.resourceClient, t.resource)

		Expect(funcs.Delete(ctx, t.resource)).To(Succeed())

		_, err := test.GetResourceAndError(ctx, t.resourceClient, t.resource)
		Expect(apierrors.IsNotFound(err)).To(BeTrue())
	})
}

func testNoopFederator() {
	var t *testDriver

	BeforeEach(func() {
		t = newTestDriver()
	})

	It("should not fail", func(ctx SpecContext) {
		f := federate.NewNoopFederator()

		Expect(f.Distribute(ctx, t.resource)).To(Succeed())
		Expect(f.Delete(ctx, t.resource)).To(Succeed())
	})
}

func testCompositeFederator() {
	var (
		t                    *testDriver
		composite            federate.Federator
		federator1           *federate.FederatorFuncs
		federator1Distribute chan any
		federator1Delete     chan any
		federator2           *federate.FederatorFuncs
		federator2Distribute chan any
		federator2Delete     chan any
	)

	BeforeEach(func() {
		t = newTestDriver()

		federator1Distribute = make(chan any, 10)
		federator1Delete = make(chan any, 10)
		federator2Distribute = make(chan any, 10)
		federator2Delete = make(chan any, 10)

		federator1 = &federate.FederatorFuncs{
			DistributeFunc: func(_ context.Context, _ runtime.Object) error {
				federator1Distribute <- true
				return nil
			},
			DeleteFunc: func(_ context.Context, _ runtime.Object) error {
				federator1Delete <- true
				return nil
			},
		}

		federator2 = &federate.FederatorFuncs{
			DistributeFunc: func(_ context.Context, _ runtime.Object) error {
				federator2Distribute <- true
				return nil
			},
			DeleteFunc: func(_ context.Context, _ runtime.Object) error {
				federator2Delete <- true
				return nil
			},
		}

		composite = federate.NewCompositeFederator(federator1, federator2)
	})

	It("should invoke all the functions", func(ctx SpecContext) {
		Expect(composite.Distribute(ctx, t.resource)).To(Succeed())
		Expect(federator1Distribute).To(Receive())
		Expect(federator1Distribute).NotTo(Receive())
		Expect(federator2Distribute).To(Receive())
		Expect(federator2Distribute).NotTo(Receive())

		Expect(composite.Delete(ctx, t.resource)).To(Succeed())
		Expect(federator1Delete).To(Receive())
		Expect(federator1Delete).NotTo(Receive())
		Expect(federator2Delete).To(Receive())
		Expect(federator2Delete).NotTo(Receive())
	})

	When("the first Federator fails", func() {
		It("should fail fast and not invoke the second", func(ctx SpecContext) {
			federator1.DistributeFunc = func(_ context.Context, _ runtime.Object) error {
				return errors.New("mock error")
			}
			federator1.DeleteFunc = federator1.DistributeFunc

			Expect(composite.Distribute(ctx, t.resource)).NotTo(Succeed())
			Expect(federator2Distribute).NotTo(Receive())

			Expect(composite.Delete(ctx, t.resource)).NotTo(Succeed())
			Expect(federator2Delete).NotTo(Receive())
		})
	})
}

type testDriver struct {
	resource           *corev1.Pod
	localClusterID     string
	federatorNamespace string
	targetNamespace    string
	keepMetadataFields []string
	identifyingLabels  []string
	dynClient          *dynamicfake.FakeDynamicClient
	resourceClient     dynamic.ResourceInterface
	restMapper         meta.RESTMapper
	initObjs           []runtime.Object
}

func newTestDriver() *testDriver {
	t := &testDriver{
		resource:           test.NewPod(test.LocalNamespace),
		localClusterID:     "east",
		federatorNamespace: test.RemoteNamespace,
		targetNamespace:    test.RemoteNamespace,
	}

	var gvr *schema.GroupVersionResource

	t.dynClient = dynamicfake.NewSimpleDynamicClient(scheme.Scheme, test.PrepInitialClientObjs("", t.localClusterID, t.initObjs...)...)
	fake.AddBasicReactors(&t.dynClient.Fake)

	t.restMapper, gvr = test.GetRESTMapperAndGroupVersionResourceFor(t.resource)
	t.resourceClient = t.dynClient.Resource(*gvr).Namespace(t.targetNamespace)

	return t
}

func (t *testDriver) verifyResource(ctx context.Context) {
	test.VerifyResource(ctx, t.resourceClient, t.resource, t.targetNamespace, t.localClusterID)
}

func (t *testDriver) setIdentifyingLabels() {
	t.identifyingLabels = []string{"IDLabel1", "IDLabel2"}

	for i, l := range t.identifyingLabels {
		t.resource.Labels[l] = strconv.Itoa(i)
	}
}
