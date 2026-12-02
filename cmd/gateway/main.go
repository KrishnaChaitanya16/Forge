// Command gateway is the Forge wake-on-request reverse proxy.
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
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	"github.com/KrishnaChaitanya16/Forge/pkg/api/v1alpha1"
	gw "github.com/KrishnaChaitanya16/Forge/pkg/gateway"
)

func main() {
	ctrl.SetLogger(zap.New())
	log := ctrl.Log.WithName("setup")

	if err := run(); err != nil {
		log.Error(err, "gateway exited")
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

	var (
		domain              string
		apiURL              string
		apiToken            string
		listenAddr          string
		metricsAddr         string
		maxConcurrentWakes  int
		maxPendingWakes     int
	)
	flag.StringVar(&domain, "domain", "", "preview URL domain suffix, e.g. preview.local")
	flag.StringVar(&apiURL, "api-url", "http://forge-api:8080", "base URL of the Forge API server")
	flag.StringVar(&apiToken, "api-token", "", "bearer token for the Forge API server (optional)")
	flag.StringVar(&listenAddr, "listen", ":8090", "address the gateway HTTP server listens on")
	flag.StringVar(&metricsAddr, "metrics-addr", ":8081", "address the Prometheus metrics server listens on")
	flag.IntVar(&maxConcurrentWakes, "max-concurrent-restorations", 3, "max simultaneous environment restorations")
	flag.IntVar(&maxPendingWakes, "max-pending-restorations", 5, "max queued restoration requests before 429")
	flag.Parse()

	if domain == "" {
		return fmt.Errorf("--domain must be set")
	}

	mgr, err := ctrl.NewManager(ctrl.GetConfigOrDie(), ctrl.Options{
		Scheme:  scheme,
		Metrics: metricsserver.Options{BindAddress: metricsAddr},
		// Gateway only needs a cluster-scoped cache for the Environment CRD.
		Cache: cache.Options{},
		// No leader election — the gateway is stateless and can run N replicas.
		LeaderElection: false,
	})
	if err != nil {
		return fmt.Errorf("create manager: %w", err)
	}

	envCache := gw.NewCache(mgr.GetCache())
	sem := gw.NewRestoreSemaphore(maxConcurrentWakes, maxPendingWakes)
	handler := gw.NewHandler(envCache, mgr.GetClient(), sem, apiURL, domain, apiToken)

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", gw.HealthHandler)
	mux.Handle("/", handler)

	srv := &http.Server{
		Addr:    listenAddr,
		Handler: mux,
	}

	// Start the HTTP server as a runnable inside the manager so it honours
	// the manager's graceful shutdown.
	if err := mgr.Add(newHTTPRunnable(srv)); err != nil {
		return fmt.Errorf("add http runnable: %w", err)
	}

	ctrl.Log.Info("starting gateway", "listen", listenAddr, "domain", domain)
	return mgr.Start(ctrl.SetupSignalHandler())
}

// httpRunnable wraps an http.Server as a controller-runtime Runnable.
type httpRunnable struct{ srv *http.Server }

func newHTTPRunnable(srv *http.Server) *httpRunnable { return &httpRunnable{srv} }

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
