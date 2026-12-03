// Package kubernetes adds lnd nodes by scaling the lnd StatefulSet. Node ids are the pod names
// (<statefulset>-<ordinal>).
package kubernetes

import (
	"context"
	"fmt"

	"github.com/Lmare/lightning-playground/api/internal/business/account/domain"
	"github.com/Lmare/lightning-playground/api/internal/business/account/port"
	exception "github.com/Lmare/lightning-playground/api/internal/shared/exception"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8s "k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

// NodeProvisioner implements port.NodeProvisioner on the scale subresource of a StatefulSet. It
// only reads and updates that subresource: the Role of the api allows nothing else.
type NodeProvisioner struct {
	client      k8s.Interface
	namespace   string
	statefulSet string
}

var _ port.NodeProvisioner = (*NodeProvisioner)(nil)

// NewNodeProvisioner builds the provisioner on a client.
func NewNodeProvisioner(client k8s.Interface, namespace, statefulSet string) *NodeProvisioner {
	return &NodeProvisioner{client: client, namespace: namespace, statefulSet: statefulSet}
}

// NewInClusterNodeProvisioner builds the provisioner from the service account of the pod.
func NewInClusterNodeProvisioner(namespace, statefulSet string) (*NodeProvisioner, error) {
	config, err := rest.InClusterConfig()
	if err != nil {
		return nil, exception.NewError("Kubernetes in-cluster configuration", err)
	}
	client, err := k8s.NewForConfig(config)
	if err != nil {
		return nil, exception.NewError("Kubernetes client", err)
	}
	return NewNodeProvisioner(client, namespace, statefulSet), nil
}

// Requested lists the pods the StatefulSet runs or starts, oldest first.
func (p *NodeProvisioner) Requested(ctx context.Context) ([]string, error) {
	scale, err := p.client.AppsV1().StatefulSets(p.namespace).GetScale(ctx, p.statefulSet, metav1.GetOptions{})
	if err != nil {
		return nil, exception.NewError("Cannot read the scale of "+p.statefulSet, err)
	}
	ids := make([]string, 0, scale.Spec.Replicas)
	for i := int32(0); i < scale.Spec.Replicas; i++ {
		ids = append(ids, p.nodeID(i))
	}
	return ids, nil
}

// AddNode scales to seen+1 replicas, from the version it read: of two instances asking at once,
// the API server refuses the second one.
func (p *NodeProvisioner) AddNode(ctx context.Context, seen int) (string, error) {
	statefulSets := p.client.AppsV1().StatefulSets(p.namespace)
	scale, err := statefulSets.GetScale(ctx, p.statefulSet, metav1.GetOptions{})
	if err != nil {
		return "", exception.NewError("Cannot read the scale of "+p.statefulSet, err)
	}
	if int(scale.Spec.Replicas) != seen {
		return "", domain.ErrProvisioningConflict
	}
	scale.Spec.Replicas = int32(seen + 1)
	if _, err := statefulSets.UpdateScale(ctx, p.statefulSet, scale, metav1.UpdateOptions{}); err != nil {
		if apierrors.IsConflict(err) {
			return "", domain.ErrProvisioningConflict
		}
		return "", exception.NewError("Cannot scale "+p.statefulSet, err)
	}
	return p.nodeID(int32(seen)), nil
}

func (p *NodeProvisioner) nodeID(ordinal int32) string {
	return fmt.Sprintf("%s-%d", p.statefulSet, ordinal)
}
