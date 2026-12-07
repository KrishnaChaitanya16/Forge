package gateway

import (
	"testing"

	"github.com/KrishnaChaitanya16/Forge/pkg/api/v1alpha1"
)

func TestAppServiceHost_TargetsTheAppServiceNotTheGatewayAlias(t *testing.T) {
	env := &v1alpha1.Environment{}
	env.Name = "payments-pr-1"
	env.Status.NamespaceName = "forge-payments-pr-1"

	got := appServiceHost(env)
	if want := "payments-pr-1.forge-payments-pr-1.svc.cluster.local"; got != want {
		t.Fatalf("appServiceHost = %q, want %q", got, want)
	}
}
