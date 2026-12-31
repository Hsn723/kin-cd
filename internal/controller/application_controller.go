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
	"reflect"
	"slices"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	v1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	kincdv1 "github.com/hsn723/kin-cd/api/v1"
	kinclient "github.com/hsn723/kin-cd/internal/client"
	"github.com/hsn723/kin-cd/internal/typeloader"
	"github.com/hsn723/kin-cd/internal/validator"
	"github.com/hsn723/kinon"
	"github.com/kintone-labs/go-kintone"
)

const (
	finalizerName = "kin-cd.atelierhsn.com/finalizer"

	fieldOwner client.FieldOwner = "kin-cd"

	ownerAnnotation = "kin-cd.atelierhsn.com/owner"
)

// ApplicationReconciler reconciles a Application object
type ApplicationReconciler struct {
	client.Client
	Scheme *runtime.Scheme
	// workaround for https://github.com/kubernetes-sigs/controller-runtime/issues/550
	ReadClient    client.Reader
	KintoneClient kinclient.IKintoneClient
}

// +kubebuilder:rbac:groups=kin-cd.atelierhsn.com,resources=applications,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=kin-cd.atelierhsn.com,resources=applications/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=kin-cd.atelierhsn.com,resources=applications/finalizers,verbs=update
// +kubebuilder:rbac:groups="",resources=secrets,verbs=get;list;watch
// +kubebuilder:rbac:groups=kin-cd.atelierhsn.com,resources=applicationpolicies,verbs=get;list
// +kubebuilder:rbac:groups="",resources=namespaces,verbs=get

// Reconcile is part of the main kubernetes reconciliation loop which aims to
// move the current state of the cluster closer to the desired state.
func (r *ApplicationReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	logger := logf.FromContext(ctx)

	app := &kincdv1.Application{}
	if err := r.Get(ctx, req.NamespacedName, app); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if !app.DeletionTimestamp.IsZero() {
		logger.Info("finalizing", "name", app.Name, "namespace", app.Namespace)
		return ctrl.Result{}, r.finalize(ctx, app)
	}

	if err := validator.Validate(ctx, r.ReadClient, *app); err != nil {
		logger.Error(err, "failed to validate application", "name", app.Name, "namespace", app.Namespace)
		meta.SetStatusCondition(&app.Status.Conditions, v1.Condition{
			Type:    kincdv1.ConditionTypeValid,
			Status:  v1.ConditionFalse,
			Reason:  "ValidationFailed",
			Message: err.Error(),
		})
		if updateErr := r.Status().Update(ctx, app); updateErr != nil {
			logger.Error(updateErr, "failed to update status after validation failure", "name", app.Name, "namespace", app.Namespace)
			return ctrl.Result{}, updateErr
		}
		return ctrl.Result{}, err
	}

	meta.SetStatusCondition(&app.Status.Conditions, v1.Condition{
		Type:    kincdv1.ConditionTypeValid,
		Status:  v1.ConditionTrue,
		Reason:  "Validated",
		Message: "Application is permitted by ApplicationPolicies",
	})

	if err := r.Status().Update(ctx, app); err != nil {
		logger.Error(err, "failed to update status after validation success", "name", app.Name, "namespace", app.Namespace)
		return ctrl.Result{}, err
	}

	result, err := r.reconcile(ctx, app)
	if err != nil {
		logger.Error(err, "failed to reconcile", "name", app.Name, "namespace", app.Namespace)
		meta.SetStatusCondition(&app.Status.Conditions, v1.Condition{
			Type:    kincdv1.ConditionTypeSynced,
			Status:  v1.ConditionFalse,
			Reason:  "ApplicationOutOfSync",
			Message: err.Error(),
		})
		if updateErr := r.Status().Update(ctx, app); updateErr != nil {
			logger.Error(updateErr, "failed to update status after reconcile failure", "name", app.Name, "namespace", app.Namespace)
			return ctrl.Result{}, updateErr
		}
	}
	return result, err
}

func (r *ApplicationReconciler) finalize(ctx context.Context, app *kincdv1.Application) error {
	if !controllerutil.ContainsFinalizer(app, finalizerName) {
		return nil
	}

	logger := logf.FromContext(ctx)
	logger.Info("cleaning up cross-namespace resources", "name", app.Name, "namespace", app.Namespace, "targetNamespace", app.Spec.Target.TargetNamespace)

	resourceList := &unstructured.UnstructuredList{}
	resourceList.SetGroupVersionKind(app.GetTargetGroupVersionKind())
	listOpts := &client.ListOptions{
		Namespace: app.Spec.Target.TargetNamespace,
	}
	if err := r.ReadClient.List(ctx, resourceList, listOpts); err != nil {
		return err
	}

	for _, resource := range resourceList.Items {
		if !r.isOwnedByApplication(app, &resource) {
			continue
		}
		if err := r.Delete(ctx, &resource); err != nil {
			logger.Error(err, "failed to delete resource", "name", resource.GetName(), "namespace", resource.GetNamespace())
			return err
		}
	}

	logger.Info("done finalizing", "name", app.Name, "namespace", app.Namespace)
	controllerutil.RemoveFinalizer(app, finalizerName)
	return r.Update(ctx, app)
}

func (r *ApplicationReconciler) reconcile(ctx context.Context, app *kincdv1.Application) (ctrl.Result, error) {
	kintoneApp, err := r.getKintoneApp(ctx, app)
	if err != nil {
		return ctrl.Result{}, err
	}

	records, count, err := r.KintoneClient.GetAppRecords(kintoneApp, app.Spec.Source.QueryString)
	if err != nil {
		return ctrl.Result{}, err
	}

	logger := logf.FromContext(ctx)
	logger.Info("fetched records", "name", app.Name, "namespace", app.Namespace, "count", count)

	toApply, toDelete, err := r.planChanges(app, records)
	if err != nil {
		return ctrl.Result{}, err
	}

	logger.Info("planned changes", "name", app.Name, "namespace", app.Namespace, "toApply", len(toApply), "toDelete", len(toDelete))

	for _, record := range toApply {
		if err := r.applyRecord(ctx, app, record); err != nil {
			return ctrl.Result{}, err
		}
	}

	for _, record := range toDelete {
		if err := r.deleteRecord(ctx, app, record); err != nil {
			return ctrl.Result{}, err
		}
	}

	logger.Info("done reconciling application", "name", app.Name, "namespace", app.Namespace)
	meta.SetStatusCondition(&app.Status.Conditions, v1.Condition{
		Type:    kincdv1.ConditionTypeSynced,
		Status:  v1.ConditionTrue,
		Reason:  "Synced",
		Message: "Application synced successfully",
	})

	return ctrl.Result{RequeueAfter: app.Spec.Source.PollingInterval.Duration}, r.Status().Update(ctx, app)
}

func (r *ApplicationReconciler) applyRecord(ctx context.Context, app *kincdv1.Application, record *kintone.Record) error {
	t, err := typeloader.Load(ctx, app.Spec.Target.TargetResourceDefinition, app.Spec.Target.TargetResource.Kind+"Spec")
	if err != nil {
		return err
	}
	v := reflect.New(t).Interface()
	rawRecord, err := r.KintoneClient.GetRawRecord(record)
	if err != nil {
		return err
	}
	if err := kinon.Unmarshal(rawRecord, v); err != nil {
		return err
	}
	spec, err := runtime.DefaultUnstructuredConverter.ToUnstructured(v)
	if err != nil {
		return err
	}
	obj := &unstructured.Unstructured{Object: map[string]any{"spec": spec}}
	obj.SetGroupVersionKind(app.GetTargetGroupVersionKind())
	obj.SetNamespace(r.getTargetNamespace(app))
	obj.SetName(fmt.Sprintf("%s-%d", app.Name, record.Id()))

	if err := r.trackResourceOwnership(app, obj); err != nil {
		return err
	}

	ac := client.ApplyConfigurationFromUnstructured(obj)
	if err := r.Apply(ctx, ac, fieldOwner, client.ForceOwnership); err != nil {
		return err
	}
	logger := logf.FromContext(ctx)
	logger.Info("applied resource", "name", obj.GetName(), "namespace", obj.GetNamespace(), "gvk", obj.GroupVersionKind())
	return nil
}

func (r *ApplicationReconciler) deleteRecord(ctx context.Context, app *kincdv1.Application, record *kintone.Record) error {
	obj := &unstructured.Unstructured{}
	obj.SetGroupVersionKind(app.GetTargetGroupVersionKind())
	obj.SetNamespace(r.getTargetNamespace(app))
	obj.SetName(fmt.Sprintf("%s-%d", app.Name, record.Id()))

	if err := r.ReadClient.Get(ctx, client.ObjectKeyFromObject(obj), obj); err != nil {
		return client.IgnoreNotFound(err)
	}

	logger := logf.FromContext(ctx)
	if !r.isOwnedByApplication(app, obj) {
		logger.Error(fmt.Errorf("resource %s/%s is not owned by application %s/%s", obj.GetNamespace(), obj.GetName(), app.Namespace, app.Name), "skipping deletion")
		return nil
	}
	if err := r.Delete(ctx, obj); err != nil {
		return err
	}
	logger.Info("deleted resource", "name", obj.GetName(), "namespace", obj.GetNamespace(), "gvk", obj.GroupVersionKind())
	return nil
}

func (r *ApplicationReconciler) trackResourceOwnership(app *kincdv1.Application, obj client.Object) error {
	annotations := obj.GetAnnotations()
	if annotations == nil {
		annotations = make(map[string]string)
	}
	annotations[ownerAnnotation] = app.Namespace + "/" + app.Name
	obj.SetAnnotations(annotations)

	if obj.GetNamespace() == app.Namespace {
		return ctrl.SetControllerReference(app, obj, r.Scheme)
	}

	if !controllerutil.ContainsFinalizer(app, finalizerName) {
		controllerutil.AddFinalizer(app, finalizerName)
		if err := r.Update(context.Background(), app); err != nil {
			return err
		}
	}
	return nil
}

func (r *ApplicationReconciler) planChanges(app *kincdv1.Application, records []*kintone.Record) ([]*kintone.Record, []*kintone.Record, error) {
	if app.Spec.Source.ProcessManagement == nil {
		return records, nil, nil
	}
	var toApply []*kintone.Record
	var toDelete []*kintone.Record
	for _, record := range records {
		statusField, ok := record.Fields["Status"].(kintone.StatusField)
		if !ok {
			return nil, nil, fmt.Errorf("record %v does not have a valid Status field", record)
		}
		status := string(statusField)
		if slices.Contains(app.Spec.Source.ProcessManagement.Apply, status) {
			toApply = append(toApply, record)
		}
		if slices.Contains(app.Spec.Source.ProcessManagement.Delete, status) {
			toDelete = append(toDelete, record)
		}
	}
	return toApply, toDelete, nil
}

func (r *ApplicationReconciler) getKintoneApp(ctx context.Context, app *kincdv1.Application) (*kintone.App, error) {
	token, err := r.getKintoneToken(ctx, app)
	if err != nil {
		return nil, err
	}
	kintoneApp := &kintone.App{
		Domain:   app.Spec.Source.Domain,
		AppId:    app.Spec.Source.AppID,
		ApiToken: token,
	}
	if app.Spec.Source.GuestSpaceID != nil {
		kintoneApp.GuestSpaceId = *app.Spec.Source.GuestSpaceID
	}
	return kintoneApp, nil
}

func (r *ApplicationReconciler) getKintoneToken(ctx context.Context, app *kincdv1.Application) (string, error) {
	if app.Spec.Source.RecordPullSecretRef == nil {
		return "", nil
	}
	secret := &corev1.Secret{}
	if err := r.Get(ctx, client.ObjectKey{Namespace: app.Namespace, Name: app.Spec.Source.RecordPullSecretRef.Name}, secret); err != nil {
		return "", err
	}
	tokenBytes, ok := secret.Data["token"]
	if !ok {
		return "", fmt.Errorf("token not found in secret %s/%s", app.Namespace, app.Spec.Source.RecordPullSecretRef.Name)
	}
	return string(tokenBytes), nil
}

func (r *ApplicationReconciler) isOwnedByApplication(app *kincdv1.Application, obj client.Object) bool {
	return obj.GetAnnotations()[ownerAnnotation] == app.Namespace+"/"+app.Name
}

func (r *ApplicationReconciler) getTargetNamespace(app *kincdv1.Application) string {
	if app.Spec.Target.TargetNamespace != "" {
		return app.Spec.Target.TargetNamespace
	}
	return app.Namespace
}

// SetupWithManager sets up the controller with the Manager.
func (r *ApplicationReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&kincdv1.Application{}).
		Named("application").
		Complete(r)
}
