// Command webhook receives GitHub webhook events for Forge.
package main

import (
	"context"
	"flag"
	"fmt"
	"net/http"
	"os"

	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	"github.com/KrishnaChaitanya16/Forge/pkg/api/v1alpha1"
	"github.com/KrishnaChaitanya16/Forge/pkg/webhook"
)

func main() {
	ctrl.SetLogger(zap.New())
	log := ctrl.Log.WithName("setup")
	if err := run(); err != nil {
		log.Error(err, "webhook server exited")
		os.Exit(1)
	}
}

func run() error {
	scheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		return fmt.Errorf("add client-go scheme: %w", err)
	}
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		return fmt.Errorf("add forge scheme: %w", err)
	}

	var listenAddr, metricsAddr, webhookSecret, githubToken string
	flag.StringVar(&listenAddr, "listen", ":8080", "address to listen on")
	flag.StringVar(&metricsAddr, "metrics-addr", ":8081", "Prometheus metrics address")
	flag.StringVar(&webhookSecret, "webhook-secret", "", "GitHub webhook HMAC secret")
	flag.StringVar(&githubToken, "github-token", "", "GitHub token for drift check API calls")
	flag.Parse()

	mgr, err := ctrl.NewManager(ctrl.GetConfigOrDie(), ctrl.Options{
		Scheme:         scheme,
		Metrics:        metricsserver.Options{BindAddress: metricsAddr},
		LeaderElection: false,
	})
	if err != nil {
		return fmt.Errorf("create manager: %w", err)
	}

	dc := webhook.NewDriftChecker(githubToken)
	wh := webhook.NewHandler(mgr.GetClient(), dc, webhookSecret)

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", webhook.HealthHandler)
	mux.Handle("/webhook/github", wh)

	httpSrv := &http.Server{Addr: listenAddr, Handler: mux}
	if err := mgr.Add(&httpRunnable{httpSrv}); err != nil {
		return fmt.Errorf("add http runnable: %w", err)
	}

	ctrl.Log.Info("starting webhook server", "listen", listenAddr)
	return mgr.Start(ctrl.SetupSignalHandler())
}

type httpRunnable struct{ srv *http.Server }

func (r *httpRunnable) Start(ctx context.Context) error {
	errCh := make(chan error, 1)
	go func() { errCh <- r.srv.ListenAndServe() }()
	select {
	case <-ctx.Done():
		return r.srv.Shutdown(context.Background())
	case err := <-errCh:
		if err == http.ErrServerClosed {
			return nil
		}
		return err
	}
}
