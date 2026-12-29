/*
Copyright 2026 Hsn723.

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

package controller

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/kintone-labs/go-kintone"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/stretchr/testify/assert"
	"go.uber.org/mock/gomock"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/config"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	kincdv1 "github.com/hsn723/kin-cd/api/v1"
	kinclient "github.com/hsn723/kin-cd/internal/client"
	"github.com/hsn723/kin-cd/internal/testutil"
	mock_client "github.com/hsn723/kin-cd/mock/client"
)

const (
	widgetModule  = "example.com/widget"
	widgetVersion = "v1.0.0"
	widgetTypes   = `package v1

type WidgetSpec struct {
	Name string ` + "`json:\"name\" kinon:\"name\"`" + `
}
`
)

func shouldCreateNamespace(ctx context.Context, namespace string) {
	By("creating namespace")
	err := k8sClient.Create(ctx, &corev1.Namespace{
		Name: namespace,
	})
	Expect(err).NotTo(HaveOccurred())
}

func newWidget() *unstructured.Unstructured {
	w := &unstructured.Unstructured{}
	w.SetAPIVersion("test.atelierhsn.com/v1")
	w.SetKind("Widget")
	return w
}

func newWidgetPolicy(namespace, targetNamespace string) *kincdv1.ApplicationPolicy {
	byName := func(name string) metav1.LabelSelector {
		return metav1.LabelSelector{MatchLabels: map[string]string{corev1.LabelMetadataName: name}}
	}
	return &kincdv1.ApplicationPolicy{
		Name:      "policy",
		Namespace: namespace,
		Spec: kincdv1.ApplicationPolicySpec{
			ApplicationPolicyRules: []kincdv1.ApplicationPolicyRule{{
				SourceNamespace: byName(namespace),
				TargetNamespace: byName(targetNamespace),
				Resources: []metav1.GroupVersionKind{
					{Group: "test.atelierhsn.com", Version: "v1", Kind: "Widget"},
				},
			}},
		},
	}
}

func getWidget(ctx context.Context, name, namespace string) (*unstructured.Unstructured, error) {
	w := newWidget()
	err := k8sClient.Get(ctx, client.ObjectKey{Name: name, Namespace: namespace}, w)
	return w, err
}

func newApplication(namespace string) *kincdv1.Application {
	return &kincdv1.Application{
		Name: "app", Namespace: namespace,
		Spec: kincdv1.ApplicationSpec{
			Source: kincdv1.ApplicationSourceSpec{
				Domain:          "example.cybozu.com",
				AppID:           1,
				PollingInterval: &metav1.Duration{Duration: 200 * time.Millisecond},
			},
			Target: kincdv1.ApplicationTargetSpec{
				TargetNamespace:          namespace,
				TargetResource:           metav1.GroupVersionKind{Group: "test.atelierhsn.com", Version: "v1", Kind: "Widget"},
				TargetResourceDefinition: widgetModule + "@" + widgetVersion + "//api/v1",
			},
		},
	}
}

func syncedStatus(ctx context.Context, app *kincdv1.Application) (metav1.ConditionStatus, error) {
	actual := &kincdv1.Application{}
	if err := k8sClient.Get(ctx, client.ObjectKeyFromObject(app), actual); err != nil {
		return "", err
	}
	cond := meta.FindStatusCondition(actual.Status.Conditions, kincdv1.ConditionTypeSynced)
	if cond == nil {
		return "", fmt.Errorf("no %s condition", kincdv1.ConditionTypeSynced)
	}
	return cond.Status, nil
}

func testRecord(id uint64, status string) *kintone.Record {
	return kintone.NewRecordWithId(id, map[string]any{
		"Status": kintone.StatusField(status),
	})
}

func TestPlanChanges(t *testing.T) {
	t.Parallel()
	approved := testRecord(1, "Approved")
	retired := testRecord(2, "Retired")
	draft := testRecord(3, "Draft")
	noStatus := kintone.NewRecordWithId(4, map[string]any{})
	pm := &kincdv1.ApplicationProcessManagement{
		Apply:  []string{"Approved"},
		Delete: []string{"Retired"},
	}

	cases := []struct {
		pm       *kincdv1.ApplicationProcessManagement
		errFunc  assert.ErrorAssertionFunc
		title    string
		records  []*kintone.Record
		toApply  []*kintone.Record
		toDelete []*kintone.Record
	}{
		{
			title:   "NoProcessManagement",
			records: []*kintone.Record{approved, draft},
			toApply: []*kintone.Record{approved, draft},
			errFunc: assert.NoError,
		},
		{
			title:    "SplitByStatus",
			pm:       pm,
			records:  []*kintone.Record{approved, retired, draft},
			toApply:  []*kintone.Record{approved},
			toDelete: []*kintone.Record{retired},
			errFunc:  assert.NoError,
		},
		{
			title:   "MissingStatus",
			pm:      pm,
			records: []*kintone.Record{noStatus},
			errFunc: assert.Error,
		},
	}

	for _, tc := range cases {
		t.Run(tc.title, func(t *testing.T) {
			t.Parallel()
			app := &kincdv1.Application{Spec: kincdv1.ApplicationSpec{
				Source: kincdv1.ApplicationSourceSpec{
					ProcessManagement: tc.pm,
				},
			}}
			r := &ApplicationReconciler{}

			toApply, toDelete, err := r.planChanges(app, tc.records)
			tc.errFunc(t, err)
			assert.Equal(t, tc.toApply, toApply)
			assert.Equal(t, tc.toDelete, toDelete)
		})
	}
}

func TestIsOwnedByApplication(t *testing.T) {
	t.Parallel()
	cases := []struct {
		annotations map[string]string
		title       string
		expected    bool
	}{
		{title: "Owned", annotations: map[string]string{ownerAnnotation: "default/app"}, expected: true},
		{title: "OtherNamespace", annotations: map[string]string{ownerAnnotation: "other/app"}},
		{title: "OtherName", annotations: map[string]string{ownerAnnotation: "default/other"}},
		{title: "NoAnnotation"},
	}
	for _, tc := range cases {
		t.Run(tc.title, func(t *testing.T) {
			t.Parallel()
			app := &kincdv1.Application{ObjectMeta: metav1.ObjectMeta{Name: "app", Namespace: "default"}}
			obj := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Annotations: tc.annotations}}
			r := &ApplicationReconciler{}
			assert.Equal(t, tc.expected, r.isOwnedByApplication(app, obj))
		})
	}
}

func TestGetKintoneApp(t *testing.T) {
	t.Parallel()
	ref := &corev1.LocalObjectReference{Name: "token"}
	guestSpaceID := uint64(5)
	cases := []struct {
		ref     *corev1.LocalObjectReference
		data    map[string][]byte
		errFunc assert.ErrorAssertionFunc
		title   string
		token   string
	}{
		{title: "NoSecretRef", errFunc: assert.NoError},
		{title: "TokenFromSecret", ref: ref, data: map[string][]byte{"token": []byte("hoge")}, token: "hoge", errFunc: assert.NoError},
		{title: "MissingKey", ref: ref, data: map[string][]byte{}, errFunc: assert.Error},
		{title: "MissingSecret", ref: ref, errFunc: assert.Error},
	}

	for _, tc := range cases {
		t.Run(tc.title, func(t *testing.T) {
			t.Parallel()
			builder := fake.NewClientBuilder()
			if tc.data != nil {
				builder.WithObjects(&corev1.Secret{
					ObjectMeta: metav1.ObjectMeta{Name: "token", Namespace: "default"},
					Data:       tc.data,
				})
			}
			r := &ApplicationReconciler{Client: builder.Build()}
			app := &kincdv1.Application{
				ObjectMeta: metav1.ObjectMeta{Name: "app", Namespace: "default"},
				Spec: kincdv1.ApplicationSpec{
					Source: kincdv1.ApplicationSourceSpec{
						Domain:              "example.cybozu.com",
						AppID:               1,
						GuestSpaceID:        &guestSpaceID,
						RecordPullSecretRef: tc.ref,
					},
				},
			}

			actual, err := r.getKintoneApp(context.Background(), app)
			tc.errFunc(t, err)
			if err != nil {
				return
			}
			assert.Equal(t, "example.cybozu.com", actual.Domain)
			assert.Equal(t, uint64(1), actual.AppId)
			assert.Equal(t, guestSpaceID, actual.GuestSpaceId)
			assert.Equal(t, tc.token, actual.ApiToken)
		})
	}
}

var _ = Describe("Application controller", func() {
	ctx := context.Background()
	var (
		namespace string
		stopFunc  func()

		mu       sync.Mutex
		records  []*kintone.Record
		fetchErr error
		rawErr   error
		apiToken string
	)

	setRecords := func(rs ...*kintone.Record) {
		mu.Lock()
		defer mu.Unlock()
		records = rs
	}
	record := func(id uint64, name, status string) *kintone.Record {
		return kintone.NewRecordWithId(id, map[string]any{
			"name":   kintone.SingleLineTextField(name),
			"Status": kintone.StatusField(status),
		})
	}

	BeforeEach(func() {
		mu.Lock()
		records, fetchErr, rawErr, apiToken = nil, nil, nil, ""
		mu.Unlock()
		namespace = uuid.New().String()
		shouldCreateNamespace(ctx, namespace)
		GinkgoT().Setenv("CONTROLLER_NAMESPACE", namespace)
		Expect(testutil.ServeModule(widgetModule, widgetVersion, map[string]string{"api/v1/types.go": widgetTypes})).To(Succeed())

		mockKintone := mock_client.NewMockIKintoneClient(gomock.NewController(GinkgoT()))
		mockKintone.EXPECT().GetAppRecords(gomock.Any(), gomock.Any()).DoAndReturn(func(app *kintone.App, query string) ([]*kintone.Record, int, error) {
			mu.Lock()
			defer mu.Unlock()
			apiToken = app.ApiToken
			return records, len(records), fetchErr
		}).AnyTimes()
		mockKintone.EXPECT().GetRawRecord(gomock.Any()).DoAndReturn(func(r *kintone.Record) ([]byte, error) {
			mu.Lock()
			defer mu.Unlock()
			if rawErr != nil {
				return nil, rawErr
			}
			return (&kinclient.KintoneClient{}).GetRawRecord(r)
		}).AnyTimes()

		mgr, err := ctrl.NewManager(cfg, ctrl.Options{
			Scheme:         scheme.Scheme,
			LeaderElection: false,
			Metrics:        metricsserver.Options{BindAddress: "0"},
			Controller: config.Controller{
				SkipNameValidation: ptr.To(true),
			},
			Cache: cache.Options{DefaultNamespaces: map[string]cache.Config{namespace: {}}},
		})
		Expect(err).NotTo(HaveOccurred())
		reconciler := &ApplicationReconciler{
			Client:        mgr.GetClient(),
			Scheme:        mgr.GetScheme(),
			ReadClient:    mgr.GetAPIReader(),
			KintoneClient: mockKintone,
		}
		Expect(reconciler.SetupWithManager(mgr)).To(Succeed())

		mgrCtx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		stopFunc = func() {
			cancel()
			<-done
		}
		go func() {
			defer GinkgoRecover()
			defer close(done)
			Expect(mgr.Start(mgrCtx)).To(Succeed())
		}()
	})

	AfterEach(func() {
		stopFunc()
	})

	It("should apply records, using the token from the secret", func() {
		setRecords(record(1, "foo", ""))
		Expect(k8sClient.Create(ctx, &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: "token", Namespace: namespace},
			Data:       map[string][]byte{"token": []byte("hoge")},
		})).To(Succeed())
		app := newApplication(namespace)
		app.Spec.Source.RecordPullSecretRef = &corev1.LocalObjectReference{Name: "token"}
		Expect(k8sClient.Create(ctx, app)).To(Succeed())

		Eventually(func(g Gomega) {
			w, err := getWidget(ctx, "app-1", namespace)
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(w.Object["spec"]).To(Equal(map[string]any{"name": "foo"}))
			g.Expect(w.GetOwnerReferences()).To(HaveLen(1))
		}).Should(Succeed())
		Eventually(func() (metav1.ConditionStatus, error) {
			return syncedStatus(ctx, app)
		}).Should(Equal(metav1.ConditionTrue))

		mu.Lock()
		defer mu.Unlock()
		Expect(apiToken).To(Equal("hoge"))
	})

	It("should report a fetch failure in the status", func() {
		mu.Lock()
		fetchErr = fmt.Errorf("kintone is down")
		mu.Unlock()
		app := newApplication(namespace)
		Expect(k8sClient.Create(ctx, app)).To(Succeed())

		Eventually(func() (metav1.ConditionStatus, error) {
			return syncedStatus(ctx, app)
		}).Should(Equal(metav1.ConditionFalse))
	})

	It("should delete a resource once its record reaches a delete status", func() {
		setRecords(record(1, "foo", "Approved"))
		app := newApplication(namespace)
		app.Spec.Source.ProcessManagement = &kincdv1.ApplicationProcessManagement{
			Apply:  []string{"Approved"},
			Delete: []string{"Retired"},
		}
		Expect(k8sClient.Create(ctx, app)).To(Succeed())
		Eventually(func() error {
			_, err := getWidget(ctx, "app-1", namespace)
			return err
		}).Should(Succeed())

		setRecords(record(1, "foo", "Retired"))
		Eventually(func() bool {
			_, err := getWidget(ctx, "app-1", namespace)
			return k8serrors.IsNotFound(err)
		}).Should(BeTrue())
	})

	It("should not delete a resource it does not own", func() {
		w := newWidget()
		w.SetName("app-1")
		w.SetNamespace(namespace)
		Expect(k8sClient.Create(ctx, w)).To(Succeed())

		setRecords(record(1, "foo", "Retired"))
		app := newApplication(namespace)
		app.Spec.Source.ProcessManagement = &kincdv1.ApplicationProcessManagement{Delete: []string{"Retired"}}
		Expect(k8sClient.Create(ctx, app)).To(Succeed())

		Consistently(func() error {
			_, err := getWidget(ctx, "app-1", namespace)
			return err
		}).Should(Succeed())
	})

	It("should deploy to the Application's namespace when targetNamespace is omitted", func() {
		setRecords(record(1, "foo", ""))
		app := newApplication(namespace)
		app.Spec.Target.TargetNamespace = ""
		Expect(k8sClient.Create(ctx, app)).To(Succeed())

		Eventually(func() error {
			_, err := getWidget(ctx, "app-1", namespace)
			return err
		}).Should(Succeed())
	})

	It("should clean up cross-namespace resources on deletion", func() {
		target := uuid.New().String()
		shouldCreateNamespace(ctx, target)
		setRecords(record(1, "foo", ""))
		app := newApplication(namespace)
		app.Spec.Target.TargetNamespace = target
		Expect(k8sClient.Create(ctx, app)).To(Succeed())
		Eventually(func() error {
			_, err := getWidget(ctx, "app-1", target)
			return err
		}).Should(Succeed())

		Expect(k8sClient.Delete(ctx, app)).To(Succeed())
		Eventually(func() bool {
			return k8serrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKeyFromObject(app), &kincdv1.Application{}))
		}).Should(BeTrue())
		Eventually(func() bool {
			_, err := getWidget(ctx, "app-1", target)
			return k8serrors.IsNotFound(err)
		}).Should(BeTrue())
	})

	It("should report a record conversion failure in the status", func() {
		setRecords(record(1, "foo", ""))
		mu.Lock()
		rawErr = fmt.Errorf("cannot marshal record")
		mu.Unlock()
		app := newApplication(namespace)
		Expect(k8sClient.Create(ctx, app)).To(Succeed())

		Eventually(func() (metav1.ConditionStatus, error) {
			return syncedStatus(ctx, app)
		}).Should(Equal(metav1.ConditionFalse))
		_, err := getWidget(ctx, "app-1", namespace)
		Expect(k8serrors.IsNotFound(err)).To(BeTrue())
	})

	It("should apply records across namespaces when a policy permits it", func() {
		target := uuid.New().String()
		shouldCreateNamespace(ctx, target)
		setRecords(record(1, "foo", ""))
		Expect(k8sClient.Create(ctx, newWidgetPolicy(namespace, target))).To(Succeed())
		app := newApplication(namespace)
		app.Spec.Target.TargetNamespace = target
		Expect(k8sClient.Create(ctx, app)).To(Succeed())

		Eventually(func() error {
			_, err := getWidget(ctx, "app-1", target)
			return err
		}).Should(Succeed())
	})

	It("should reject a cross-namespace Application that no policy permits", func() {
		target := uuid.New().String()
		shouldCreateNamespace(ctx, target)
		setRecords(record(1, "foo", ""))
		Expect(k8sClient.Create(ctx, newWidgetPolicy(namespace, "elsewhere"))).To(Succeed())
		app := newApplication(namespace)
		app.Spec.Target.TargetNamespace = target
		Expect(k8sClient.Create(ctx, app)).To(Succeed())

		Eventually(func(g Gomega) {
			actual := &kincdv1.Application{}
			g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(app), actual)).To(Succeed())
			cond := meta.FindStatusCondition(actual.Status.Conditions, kincdv1.ConditionTypeValid)
			g.Expect(cond).NotTo(BeNil())
			g.Expect(cond.Status).To(Equal(metav1.ConditionFalse))
			g.Expect(cond.Reason).To(Equal("ValidationFailed"))
		}).Should(Succeed())
		_, err := getWidget(ctx, "app-1", target)
		Expect(k8serrors.IsNotFound(err)).To(BeTrue())
	})
})
