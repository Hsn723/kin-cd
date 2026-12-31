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

package v1

import (
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// ApplicationSpec defines the desired state of Application
type ApplicationSpec struct {
	// Target defines the target resource where the application records will be deployed.
	Target ApplicationTargetSpec `json:"target"`
	// Source defines the source of the application records.
	Source ApplicationSourceSpec `json:"source"`
}

type ApplicationSourceSpec struct {
	// GuestSpaceID is the ID of the guest space to which the application belongs.
	// +optional
	GuestSpaceID *uint64 `json:"guest_space_id,omitempty"`
	// RecordPullSecretRef is a reference to the secret that contains the credentials for pulling the application records.
	// +optional
	RecordPullSecretRef *corev1.LocalObjectReference `json:"record_pull_secret_ref,omitempty"`
	// PollingInterval is the interval at which the application records will be polled for updates.
	// +kubebuilder:default="5m"
	// +optional
	PollingInterval *metav1.Duration `json:"polling_interval,omitempty"`
	// ProcessManagement defines the process management strategy for the application.
	// +optional
	ProcessManagement *ApplicationProcessManagement `json:"process_management,omitempty"`
	// Domain is the domain of the kintone environment where the application is hosted.
	// +required
	Domain string `json:"domain"`
	// QueryString is the query string used to filter the records retrieved from the kintone application.
	// If omitted, all records will be retrieved.
	// +optional
	QueryString string `json:"query_string,omitempty"`
	// AppID is the ID of the application.
	// +required
	AppID uint64 `json:"app_id"`
}

type ApplicationTargetSpec struct {
	// TargetResource is the GVK of the resource that will be created for each application record.
	// +required
	TargetResource metav1.GroupVersionKind `json:"target_resource"`

	// TargetNamespace is the namespace where the application records will be deployed.
	// If omitted, the records will be deployed in the same namespace as the Application resource.
	// +optional
	TargetNamespace string `json:"target_namespace,omitempty"`
	// TargetResourceDefinition is the go module path of the resource that will be created for each application record.
	// If omitted, the resource will be loaded from preloaded type declarations.
	// +optional
	TargetResourceDefinition string `json:"target_resource_definition,omitempty"`
}

type ApplicationProcessManagement struct {
	// Apply indicates which process management status(es) should trigger a record creation or update.
	Apply []string `json:"apply,omitempty"`
	// Delete indicates which process management status(es) should trigger a record deletion.
	Delete []string `json:"delete,omitempty"`
}

// ApplicationStatus defines the observed state of Application.
type ApplicationStatus struct {
	// The status of each condition is one of True, False, or Unknown.
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

const (
	ConditionTypeValid  = "Valid"
	ConditionTypeSynced = "Synced"
)

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status

// Application is the Schema for the applications API
type Application struct {
	metav1.TypeMeta `json:",inline"`

	// metadata is a standard object metadata
	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// spec defines the desired state of Application
	// +required
	Spec ApplicationSpec `json:"spec"`

	// status defines the observed state of Application
	// +optional
	Status ApplicationStatus `json:"status,omitzero"`
}

// +kubebuilder:object:root=true

// ApplicationList contains a list of Application
type ApplicationList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []Application `json:"items"`
}

func init() {
	SchemeBuilder.Register(func(s *runtime.Scheme) error {
		s.AddKnownTypes(SchemeGroupVersion, &Application{}, &ApplicationList{})
		return nil
	})
}

func (a Application) GetTargetGroupVersionKind() schema.GroupVersionKind {
	return schema.GroupVersionKind{
		Group:   a.Spec.Target.TargetResource.Group,
		Version: a.Spec.Target.TargetResource.Version,
		Kind:    a.Spec.Target.TargetResource.Kind,
	}
}
