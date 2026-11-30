package cli

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	portainer "github.com/portainer/portainer/api"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	core "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	kfake "k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
)

func Test_ToggleSystemState(t *testing.T) {
	t.Parallel()
	t.Run("should skip is default (exit without error)", func(t *testing.T) {
		nsName := "default"
		kcl := &KubeClient{
			cli:        kfake.NewSimpleClientset(&core.Namespace{ObjectMeta: metav1.ObjectMeta{Name: nsName}}),
			instanceID: "instance",
		}

		err := kcl.ToggleSystemState(nsName, true)
		require.NoError(t, err)

		ns, err := kcl.cli.CoreV1().Namespaces().Get(t.Context(), nsName, metav1.GetOptions{})
		require.NoError(t, err)

		_, exists := ns.Labels[systemNamespaceLabel]
		assert.False(t, exists, "system label should not exists")
	})

	t.Run("should fail if namespace doesn't exist", func(t *testing.T) {
		nsName := "not-exist"
		kcl := &KubeClient{
			cli:        kfake.NewSimpleClientset(),
			instanceID: "instance",
		}

		err := kcl.ToggleSystemState(nsName, true)
		require.Error(t, err)
	})

	t.Run("if called with the same state, should skip (exit without error)", func(t *testing.T) {
		nsName := "namespace"
		tests := []struct {
			isSystem bool
		}{
			{isSystem: true},
			{isSystem: false},
		}

		for _, test := range tests {
			t.Run(strconv.FormatBool(test.isSystem), func(t *testing.T) {
				kcl := &KubeClient{
					cli: kfake.NewSimpleClientset(&core.Namespace{ObjectMeta: metav1.ObjectMeta{Name: nsName, Labels: map[string]string{
						systemNamespaceLabel: strconv.FormatBool(test.isSystem),
					}}}),
					instanceID: "instance",
				}

				err := kcl.ToggleSystemState(nsName, test.isSystem)
				require.NoError(t, err)

				ns, err := kcl.cli.CoreV1().Namespaces().Get(t.Context(), nsName, metav1.GetOptions{})
				require.NoError(t, err)

				assert.Equal(t, test.isSystem, isSystemNamespace(ns))
			})
		}
	})

	t.Run("for regular namespace if isSystem is true and doesn't have a label, should set the label to true", func(t *testing.T) {
		nsName := "namespace"

		config := &core.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{
				Name:      portainerConfigMapName,
				Namespace: portainerNamespace,
			},
			Data: map[string]string{
				"NamespaceAccessPolicies": `{"ns1":{"UserAccessPolicies":{"2":{"RoleId":0}}}, "ns2":{"UserAccessPolicies":{"2":{"RoleId":0}}}}`,
			},
		}

		kcl := &KubeClient{
			cli:        kfake.NewSimpleClientset(&core.Namespace{ObjectMeta: metav1.ObjectMeta{Name: nsName}}, config),
			instanceID: "instance",
		}

		err := kcl.ToggleSystemState(nsName, true)
		require.NoError(t, err)

		ns, err := kcl.cli.CoreV1().Namespaces().Get(t.Context(), nsName, metav1.GetOptions{})
		require.NoError(t, err)

		labelValue, exists := ns.Labels[systemNamespaceLabel]
		assert.True(t, exists, "system label should exists")

		assert.Equal(t, "true", labelValue)
	})

	t.Run("for default system namespace if isSystem is false and doesn't have a label, should set the label to false", func(t *testing.T) {
		nsName := "portainer"

		kcl := &KubeClient{
			cli:        kfake.NewSimpleClientset(&core.Namespace{ObjectMeta: metav1.ObjectMeta{Name: nsName}}),
			instanceID: "instance",
		}

		err := kcl.ToggleSystemState(nsName, false)
		require.NoError(t, err)

		ns, err := kcl.cli.CoreV1().Namespaces().Get(t.Context(), nsName, metav1.GetOptions{})
		require.NoError(t, err)

		labelValue, exists := ns.Labels[systemNamespaceLabel]
		assert.True(t, exists, "system label should exists")

		assert.Equal(t, "false", labelValue)
	})

	t.Run("for system namespace (with label), if called with false, should set the label", func(t *testing.T) {
		nsName := "namespace"

		kcl := &KubeClient{
			cli: kfake.NewSimpleClientset(&core.Namespace{ObjectMeta: metav1.ObjectMeta{Name: nsName, Labels: map[string]string{
				systemNamespaceLabel: "true",
			}}}),
			instanceID: "instance",
		}

		err := kcl.ToggleSystemState(nsName, false)
		require.NoError(t, err)

		ns, err := kcl.cli.CoreV1().Namespaces().Get(t.Context(), nsName, metav1.GetOptions{})
		require.NoError(t, err)

		labelValue, exists := ns.Labels[systemNamespaceLabel]
		assert.True(t, exists, "system label should exists")
		assert.Equal(t, "false", labelValue)
	})

	t.Run("for non system namespace (with label), if called with true, should set the label, and remove accesses", func(t *testing.T) {
		nsName := "ns1"

		namespace := &core.Namespace{ObjectMeta: metav1.ObjectMeta{Name: nsName, Labels: map[string]string{
			systemNamespaceLabel: "false",
		}}}

		config := &core.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{
				Name:      portainerConfigMapName,
				Namespace: portainerNamespace,
			},
			Data: map[string]string{
				"NamespaceAccessPolicies": `{"ns1":{"UserAccessPolicies":{"2":{"RoleId":0}}}, "ns2":{"UserAccessPolicies":{"2":{"RoleId":0}}}}`,
			},
		}

		kcl := &KubeClient{
			cli:        kfake.NewSimpleClientset(namespace, config),
			instanceID: "instance",
		}

		err := kcl.ToggleSystemState(nsName, true)
		require.NoError(t, err)

		ns, err := kcl.cli.CoreV1().Namespaces().Get(t.Context(), nsName, metav1.GetOptions{})
		require.NoError(t, err)

		labelValue, exists := ns.Labels[systemNamespaceLabel]
		assert.True(t, exists, "system label should exists")
		assert.Equal(t, "true", labelValue)

		expectedPolicies := map[string]portainer.K8sNamespaceAccessPolicy{
			"ns2": {UserAccessPolicies: portainer.UserAccessPolicies{2: {RoleID: 0}}},
		}

		actualPolicies, err := kcl.GetNamespaceAccessPolicies()
		require.NoError(t, err, "failed to fetch policies")
		assert.Equal(t, expectedPolicies, actualPolicies)
	})
}

func Test_GetNamespace(t *testing.T) {
	t.Parallel()

	newClient := func() *KubeClient {
		return &KubeClient{
			cli: kfake.NewSimpleClientset(
				&core.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "ns-1"}},
				&core.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "ns-2"}},
				&core.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "kube-system"}},
			),
			instanceID: "instance",
		}
	}

	t.Run("admin can fetch any namespace", func(t *testing.T) {
		kcl := newClient()
		kcl.SetIsKubeAdmin(true)
		kcl.SetClientNonAdminNamespaces(nil)

		for _, name := range []string{"ns-1", "ns-2", "kube-system"} {
			ns, err := kcl.GetNamespace(name)
			require.NoError(t, err)
			assert.Equal(t, name, ns.Name)
		}
	})

	t.Run("non-admin can fetch a namespace in their namespace access", func(t *testing.T) {
		kcl := newClient()
		kcl.SetIsKubeAdmin(false)
		kcl.SetClientNonAdminNamespaces([]string{"ns-1"})

		ns, err := kcl.GetNamespace("ns-1")
		require.NoError(t, err)
		assert.Equal(t, "ns-1", ns.Name)
	})

	t.Run("non-admin is forbidden from a namespace outside their namespace access", func(t *testing.T) {
		kcl := newClient()
		kcl.SetIsKubeAdmin(false)
		kcl.SetClientNonAdminNamespaces([]string{"ns-1"})

		_, err := kcl.GetNamespace("ns-2")
		require.Error(t, err)
		assert.True(t, k8serrors.IsForbidden(err), "expected a Forbidden error, got %v", err)
	})

	t.Run("non-admin with no namespace access is forbidden from any namespace", func(t *testing.T) {
		kcl := newClient()
		kcl.SetIsKubeAdmin(false)
		kcl.SetClientNonAdminNamespaces(nil)

		_, err := kcl.GetNamespace("ns-1")
		require.Error(t, err)
		assert.True(t, k8serrors.IsForbidden(err), "expected a Forbidden error, got %v", err)
	})
}

// TestCombineNamespacesWithResourceQuotasNilResourceQuotas exercises the case where
// GetResourceQuotas returns a nil *[]corev1.ResourceQuota alongside a NotFound error
// (the underlying List call is tolerated as NotFound), so
// CombineNamespacesWithResourceQuotas must fall back to the plain namespace list
// instead of dereferencing a nil pointer.
func TestCombineNamespacesWithResourceQuotasNilResourceQuotas(t *testing.T) {
	t.Parallel()

	clientset := kfake.NewSimpleClientset()
	clientset.PrependReactor("list", "resourcequotas", func(action ktesting.Action) (bool, runtime.Object, error) {
		return true, nil, k8serrors.NewNotFound(schema.GroupResource{Resource: "resourcequotas"}, "")
	})

	kcl := &KubeClient{
		cli:         clientset,
		instanceID:  "instance",
		isKubeAdmin: true,
	}

	namespaces := map[string]portainer.K8sNamespaceInfo{
		"ns-1": {Name: "ns-1"},
	}

	resourceQuotas, err := kcl.GetResourceQuotas("")
	require.True(t, k8serrors.IsNotFound(err))
	require.Nil(t, resourceQuotas)

	rr := httptest.NewRecorder()
	handlerErr := kcl.CombineNamespacesWithResourceQuotas(namespaces, resourceQuotas, rr)
	require.Nil(t, handlerErr)
	require.Equal(t, http.StatusOK, rr.Code)
	require.Contains(t, rr.Body.String(), "ns-1")
}
