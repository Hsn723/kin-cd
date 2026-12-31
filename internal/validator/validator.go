package validator

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"

	apiv1 "github.com/hsn723/kin-cd/api/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const (
	namespaceFile = "var/run/secrets/kubernetes.io/serviceaccount/namespace"
)

func getControllerNamespace(fsys fs.FS) (string, error) {
	if namespace := os.Getenv("CONTROLLER_NAMESPACE"); namespace != "" {
		return namespace, nil
	}
	if fsys == nil {
		fsys = os.DirFS("/")
	}
	data, err := fs.ReadFile(fsys, namespaceFile)
	if err != nil {
		return "", fmt.Errorf("could not get controller namespace: %w", err)
	}
	namespace := strings.TrimSpace(string(data))
	if namespace == "" {
		return "", fmt.Errorf("could not get controller namespace: %s is empty", namespaceFile)
	}
	return namespace, nil
}

func Validate(ctx context.Context, c client.Reader, app apiv1.Application) error {
	controllerNamespace, err := getControllerNamespace(nil)
	if err != nil {
		return err
	}
	policyList := &apiv1.ApplicationPolicyList{}
	if err := c.List(ctx, policyList, client.InNamespace(controllerNamespace)); err != nil {
		return client.IgnoreNotFound(err)
	}

	var rules []apiv1.ApplicationPolicyRule
	for _, policy := range policyList.Items {
		rules = append(rules, policy.Spec.ApplicationPolicyRules...)
	}

	// default to allow if no rules are defined.
	if len(rules) == 0 {
		return nil
	}

	targetName := app.Spec.Target.TargetNamespace
	if targetName == "" {
		targetName = app.Namespace
	}

	// same namespace deployment is always allowed.
	if targetName == app.Namespace {
		return nil
	}

	var sourceNamespace, targetNamespace corev1.Namespace
	if err := c.Get(ctx, client.ObjectKey{Name: app.Namespace}, &sourceNamespace); err != nil {
		return client.IgnoreNotFound(err)
	}
	if err := c.Get(ctx, client.ObjectKey{Name: targetName}, &targetNamespace); err != nil {
		return client.IgnoreNotFound(err)
	}

	for _, rule := range rules {
		sourceSelector, err := metav1.LabelSelectorAsSelector(&rule.SourceNamespace)
		if err != nil {
			return err
		}
		targetSelector, err := metav1.LabelSelectorAsSelector(&rule.TargetNamespace)
		if err != nil {
			return err
		}

		if sourceSelector.Matches(labels.Set(sourceNamespace.Labels)) && targetSelector.Matches(labels.Set(targetNamespace.Labels)) && slices.Contains(rule.Resources, app.Spec.Target.TargetResource) {
			return nil
		}
	}
	return fmt.Errorf("application is not permitted by any ApplicationPolicy")
}
