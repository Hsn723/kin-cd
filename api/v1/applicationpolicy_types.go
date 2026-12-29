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
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

// ApplicationPolicySpec defines the desired state of ApplicationPolicy
type ApplicationPolicySpec struct {
	// ApplicationPolicyRules defines the rules that govern the deployment of application records across namespaces.
	// +required
	ApplicationPolicyRules []ApplicationPolicyRule `json:"rules"`
}

type ApplicationPolicyRule struct {
	// SourceNamespaces defines the namespaces to which the policy applies.
	// +optional
	SourceNamespace metav1.LabelSelector `json:"sourceNamespace,omitempty"`
	// TargetNamespaces defines the namespaces that the given source namespaces can deploy application records to.
	// +optional
	TargetNamespace metav1.LabelSelector `json:"targetNamespace,omitempty"`
	// Resources defines the resources that the given source namespaces can deploy application records to.
	// +optional
	Resources []metav1.GroupVersionKind `json:"resources,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status

// ApplicationPolicy is the Schema for the applicationpolicies API
type ApplicationPolicy struct {
	metav1.TypeMeta `json:",inline"`

	// metadata is a standard object metadata
	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// spec defines the desired state of ApplicationPolicy
	// +required
	Spec ApplicationPolicySpec `json:"spec"`
}

// +kubebuilder:object:root=true

// ApplicationPolicyList contains a list of ApplicationPolicy
type ApplicationPolicyList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []ApplicationPolicy `json:"items"`
}

func init() {
	SchemeBuilder.Register(func(s *runtime.Scheme) error {
		s.AddKnownTypes(SchemeGroupVersion, &ApplicationPolicy{}, &ApplicationPolicyList{})
		return nil
	})
}
