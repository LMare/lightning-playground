package kubernetes_test

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/Lmare/lightning-playground/api/internal/business/account/domain"
	adapter "github.com/Lmare/lightning-playground/api/internal/infra/kubernetes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	autoscalingv1 "k8s.io/api/autoscaling/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

const (
	namespace   = "lightning-playground"
	statefulSet = "lnd"
)

var statefulSets = schema.GroupResource{Group: "apps", Resource: "statefulsets"}

// scaleServer answers the scale subresource of the StatefulSet like the API server would.
type scaleServer struct {
	mu              sync.Mutex
	replicas        int32
	resourceVersion string
	getErr          error
	updateErr       error
	updates         []*autoscalingv1.Scale
}

func newClient(s *scaleServer) *fake.Clientset {
	client := fake.NewSimpleClientset()
	client.PrependReactor("get", "statefulsets", func(a k8stesting.Action) (bool, runtime.Object, error) {
		if a.GetSubresource() != "scale" {
			return false, nil, nil
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.getErr != nil {
			return true, nil, s.getErr
		}
		return true, &autoscalingv1.Scale{
			ObjectMeta: metav1.ObjectMeta{Name: statefulSet, Namespace: namespace, ResourceVersion: s.resourceVersion},
			Spec:       autoscalingv1.ScaleSpec{Replicas: s.replicas},
		}, nil
	})
	client.PrependReactor("update", "statefulsets", func(a k8stesting.Action) (bool, runtime.Object, error) {
		if a.GetSubresource() != "scale" {
			return false, nil, nil
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		scale := a.(k8stesting.UpdateAction).GetObject().(*autoscalingv1.Scale)
		s.updates = append(s.updates, scale.DeepCopy())
		if s.updateErr != nil {
			return true, nil, s.updateErr
		}
		s.replicas = scale.Spec.Replicas
		return true, scale, nil
	})
	return client
}

// new-user-node case 14
func TestNodeProvisioner_RequestedListsTheOrdinals(t *testing.T) {
	server := &scaleServer{replicas: 3, resourceVersion: "7"}
	p := adapter.NewNodeProvisioner(newClient(server), namespace, statefulSet)

	ids, err := p.Requested(context.Background())

	require.NoError(t, err)
	assert.Equal(t, []string{"lnd-0", "lnd-1", "lnd-2"}, ids)
}

// new-user-node case 14
func TestNodeProvisioner_AddNodeScalesUpByOneFromTheVersionItRead(t *testing.T) {
	server := &scaleServer{replicas: 3, resourceVersion: "7"}
	p := adapter.NewNodeProvisioner(newClient(server), namespace, statefulSet)

	id, err := p.AddNode(context.Background(), 3)

	require.NoError(t, err)
	assert.Equal(t, "lnd-3", id)
	require.Len(t, server.updates, 1)
	assert.Equal(t, int32(4), server.updates[0].Spec.Replicas)
	assert.Equal(t, "7", server.updates[0].ResourceVersion, "the update carries the version it read")
	assert.Equal(t, statefulSet, server.updates[0].Name)
}

// new-user-node case 14: another instance already scaled.
func TestNodeProvisioner_AddNodeRefusesWhenTheCountMoved(t *testing.T) {
	server := &scaleServer{replicas: 4, resourceVersion: "8"}
	p := adapter.NewNodeProvisioner(newClient(server), namespace, statefulSet)

	_, err := p.AddNode(context.Background(), 3)

	assert.ErrorIs(t, err, domain.ErrProvisioningConflict)
	assert.Empty(t, server.updates, "nothing is written")
}

// new-user-node case 14: two instances read the same version, the API server refuses the second.
func TestNodeProvisioner_AddNodeMapsAnUpdateConflict(t *testing.T) {
	server := &scaleServer{
		replicas: 3, resourceVersion: "7",
		updateErr: apierrors.NewConflict(statefulSets, statefulSet, errors.New("the object has been modified")),
	}
	p := adapter.NewNodeProvisioner(newClient(server), namespace, statefulSet)

	_, err := p.AddNode(context.Background(), 3)

	assert.ErrorIs(t, err, domain.ErrProvisioningConflict)
}

// new-user-node case 14: a technical failure is not a business answer.
func TestNodeProvisioner_APIErrorsAreNotBusinessErrors(t *testing.T) {
	forbidden := apierrors.NewForbidden(statefulSets, statefulSet, errors.New("no role"))
	for name, server := range map[string]*scaleServer{
		"read refused":   {replicas: 3, getErr: forbidden},
		"update refused": {replicas: 3, updateErr: forbidden},
	} {
		t.Run(name, func(t *testing.T) {
			p := adapter.NewNodeProvisioner(newClient(server), namespace, statefulSet)

			_, addErr := p.AddNode(context.Background(), 3)
			_, listErr := p.Requested(context.Background())

			require.Error(t, addErr)
			for _, sentinel := range []error{
				domain.ErrProvisioningConflict, domain.ErrProvisioningUnsupported,
				domain.ErrNodeLimitReached, domain.ErrNodeStarting,
			} {
				assert.NotErrorIs(t, addErr, sentinel)
			}
			if server.getErr != nil {
				require.Error(t, listErr)
				assert.NotErrorIs(t, listErr, domain.ErrProvisioningUnsupported)
			}
		})
	}
}
