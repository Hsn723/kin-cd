package validator

import (
	"context"
	"errors"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	apiv1 "github.com/hsn723/kin-cd/api/v1"
)

var widget = metav1.GroupVersionKind{Group: "example.com", Version: "v1", Kind: "Widget"}

func newScheme(t *testing.T) *runtime.Scheme {
	t.Helper()
	s := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(s))
	require.NoError(t, apiv1.AddToScheme(s))
	return s
}

func newNamespace(name string) *corev1.Namespace {
	return &corev1.Namespace{Name: name, Labels: map[string]string{"team": name}}
}

func selectTeam(name string) metav1.LabelSelector {
	return metav1.LabelSelector{MatchLabels: map[string]string{"team": name}}
}

func newPolicy(name, namespace string, rules ...apiv1.ApplicationPolicyRule) *apiv1.ApplicationPolicy {
	return &apiv1.ApplicationPolicy{
		Name:      name,
		Namespace: namespace,
		Spec:      apiv1.ApplicationPolicySpec{ApplicationPolicyRules: rules},
	}
}

func newRule(source, target string) apiv1.ApplicationPolicyRule {
	return apiv1.ApplicationPolicyRule{
		SourceNamespace: selectTeam(source),
		TargetNamespace: selectTeam(target),
		Resources:       []metav1.GroupVersionKind{widget},
	}
}

// not parallel, because t.Setenv does not allow it
func TestValidate(t *testing.T) {
	otherResource := newRule("source", "target")
	otherResource.Resources = []metav1.GroupVersionKind{{Group: "example.com", Version: "v1", Kind: "Gadget"}}

	matchAll := newRule("", "")
	matchAll.SourceNamespace = metav1.LabelSelector{}
	matchAll.TargetNamespace = metav1.LabelSelector{}

	invalid := newRule("source", "target")
	invalid.SourceNamespace = metav1.LabelSelector{
		MatchExpressions: []metav1.LabelSelectorRequirement{{Key: "team", Operator: "Bogus"}},
	}

	anySource := newRule("", "target")
	anySource.SourceNamespace = metav1.LabelSelector{}

	anySourceOtherTarget := newRule("", "nobody")
	anySourceOtherTarget.SourceNamespace = metav1.LabelSelector{}

	noResources := newRule("source", "target")
	noResources.Resources = nil

	namespaces := []client.Object{newNamespace("source"), newNamespace("target")}

	denied := func(t assert.TestingT, err error, i ...interface{}) bool {
		return assert.ErrorContains(t, err, "not permitted", i...)
	}

	cases := []struct {
		title           string
		policies        []client.Object
		namespaces      []client.Object
		targetNamespace string
		errFunc         assert.ErrorAssertionFunc
	}{
		{title: "NoPolicies", errFunc: assert.NoError},
		{
			title:    "PolicyInOtherNamespaceIgnored",
			policies: []client.Object{newPolicy("a", "other", newRule("nobody", "nobody"))},
			errFunc:  assert.NoError,
		},
		{
			title:      "Allowed",
			policies:   []client.Object{newPolicy("a", "system", newRule("source", "target"))},
			namespaces: namespaces,
			errFunc:    assert.NoError,
		},
		{
			title: "AllowedBySecondPolicy",
			policies: []client.Object{
				newPolicy("a", "system", newRule("nobody", "target")),
				newPolicy("b", "system", newRule("source", "target")),
			},
			namespaces: namespaces,
			errFunc:    assert.NoError,
		},
		{
			title:           "TargetDefaultsToSource",
			policies:        []client.Object{newPolicy("a", "system", newRule("nobody", "nobody"))},
			namespaces:      namespaces,
			targetNamespace: "-",
			errFunc:         assert.NoError,
		},
		{
			title:      "EmptySelectorsMatchAll",
			policies:   []client.Object{newPolicy("a", "system", matchAll)},
			namespaces: namespaces,
			errFunc:    assert.NoError,
		},
		{
			title:      "SourceMismatch",
			policies:   []client.Object{newPolicy("a", "system", newRule("nobody", "target"))},
			namespaces: namespaces,
			errFunc:    denied,
		},
		{
			title:      "TargetMismatch",
			policies:   []client.Object{newPolicy("a", "system", newRule("source", "nobody"))},
			namespaces: namespaces,
			errFunc:    denied,
		},
		{
			title:      "ResourceMismatch",
			policies:   []client.Object{newPolicy("a", "system", otherResource)},
			namespaces: namespaces,
			errFunc:    denied,
		},
		{
			title:      "InvalidSelector",
			policies:   []client.Object{newPolicy("a", "system", invalid)},
			namespaces: namespaces,
			errFunc:    assert.Error,
		},
		{
			title:    "MissingSourceNamespace",
			policies: []client.Object{newPolicy("a", "system", newRule("source", "target"))},
			errFunc:  assert.NoError,
		},
		{
			title:      "MissingTargetNamespace",
			policies:   []client.Object{newPolicy("a", "system", newRule("source", "target"))},
			namespaces: []client.Object{newNamespace("source")},
			errFunc:    assert.NoError,
		},
		{
			title:           "SameNamespaceAlwaysAllowed",
			policies:        []client.Object{newPolicy("a", "system", newRule("nobody", "nobody"))},
			targetNamespace: "source",
			errFunc:         assert.NoError,
		},
		{
			title:      "AnySourceMatchingTarget",
			policies:   []client.Object{newPolicy("a", "system", anySource)},
			namespaces: namespaces,
			errFunc:    assert.NoError,
		},
		{
			title:      "AnySourceTargetMismatch",
			policies:   []client.Object{newPolicy("a", "system", anySourceOtherTarget)},
			namespaces: namespaces,
			errFunc:    denied,
		},
		{
			title:      "NoResourcesPermitsNothing",
			policies:   []client.Object{newPolicy("a", "system", noResources)},
			namespaces: namespaces,
			errFunc:    denied,
		},
	}

	for _, tc := range cases {
		t.Run(tc.title, func(t *testing.T) {
			t.Setenv("CONTROLLER_NAMESPACE", "system")
			c := fake.NewClientBuilder().
				WithScheme(newScheme(t)).
				WithObjects(tc.policies...).
				WithObjects(tc.namespaces...).
				Build()
			target := "target"
			switch tc.targetNamespace {
			case "-":
				target = ""
			case "source":
				target = "source"
			}
			app := apiv1.Application{
				Name:      "app",
				Namespace: "source",
				Spec: apiv1.ApplicationSpec{Target: apiv1.ApplicationTargetSpec{
					TargetNamespace: target,
					TargetResource:  widget,
				}},
			}

			err := Validate(context.Background(), c, app)
			tc.errFunc(t, err)
		})
	}
}

func TestGetControllerNamespace(t *testing.T) {
	withFile := func(content string) fstest.MapFS {
		return fstest.MapFS{namespaceFile: {Data: []byte(content)}}
	}

	cases := []struct {
		title    string
		env      string
		fsys     fstest.MapFS
		expected string
		errFunc  assert.ErrorAssertionFunc
	}{
		{
			title:    "FromEnv",
			env:      "from-env",
			fsys:     withFile("from-file"),
			expected: "from-env",
			errFunc:  assert.NoError,
		},
		{
			title:    "FromFile",
			fsys:     withFile("from-file\n"),
			expected: "from-file",
			errFunc:  assert.NoError,
		},
		{
			title:   "EmptyFile",
			fsys:    withFile(""),
			errFunc: assert.Error,
		},
		{
			title:   "MissingFile",
			fsys:    fstest.MapFS{},
			errFunc: assert.Error,
		},
	}

	for _, tc := range cases {
		t.Run(tc.title, func(t *testing.T) {
			t.Setenv("CONTROLLER_NAMESPACE", tc.env)

			actual, err := getControllerNamespace(tc.fsys)
			tc.errFunc(t, err)
			assert.Equal(t, tc.expected, actual)
		})
	}
}

func TestValidateErrors(t *testing.T) {
	t.Run("ListFailure", func(t *testing.T) {
		t.Setenv("CONTROLLER_NAMESPACE", "system")
		expected := errors.New("list failed")
		c := fake.NewClientBuilder().WithScheme(newScheme(t)).WithInterceptorFuncs(interceptor.Funcs{
			List: func(context.Context, client.WithWatch, client.ObjectList, ...client.ListOption) error {
				return expected
			},
		}).Build()

		err := Validate(context.Background(), c, apiv1.Application{})
		assert.ErrorIs(t, err, expected)
	})

	t.Run("GetNamespaceFailure", func(t *testing.T) {
		t.Setenv("CONTROLLER_NAMESPACE", "system")
		expected := errors.New("get failed")
		c := fake.NewClientBuilder().
			WithScheme(newScheme(t)).
			WithObjects(newPolicy("a", "system", newRule("source", "target"))).
			WithInterceptorFuncs(interceptor.Funcs{
				Get: func(context.Context, client.WithWatch, client.ObjectKey, client.Object, ...client.GetOption) error {
					return expected
				},
			}).Build()
		app := apiv1.Application{
			Namespace: "source",
			Spec:      apiv1.ApplicationSpec{Target: apiv1.ApplicationTargetSpec{TargetNamespace: "target"}},
		}

		err := Validate(context.Background(), c, app)
		assert.ErrorIs(t, err, expected)
	})
}
