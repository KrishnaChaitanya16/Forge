// Package provisioner creates, updates and deletes the Kubernetes objects that
// make up a preview environment. It is stateless apart from config.
package provisioner

import (
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Provisioner owns all Kubernetes object creation for environments.
type Provisioner struct {
	client client.Client
	// gatewayNamespace is named by the allow-ingress NetworkPolicy; without it
	// default-deny would block the gateway.
	gatewayNamespace string
	// registry is the address Minikube pulls from ("host.minikube.internal:5000",
	// never "localhost:5000", which inside the VM is the VM itself).
	registry string
}

// New returns a Provisioner.
func New(c client.Client, gatewayNamespace, registry string) *Provisioner {
	return &Provisioner{client: c, gatewayNamespace: gatewayNamespace, registry: registry}
}
