// Command api is the Forge REST API server.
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
	"github.com/KrishnaChaitanya16/Forge/pkg/apiserver"
)

func main() {
	ctrl.SetLogger(zap.New())
	log := ctrl.Log.WithName("setup")
	if err := run(); err != nil {
		log.Error(err, "api server exited")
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

	var listenAddr, metricsAddr string
	flag.StringVar(&listenAddr, "listen", ":8080", "address to listen on")
	flag.StringVar(&metricsAddr, "metrics-addr", ":8081", "Prometheus metrics address")
	flag.Parse()

	mgr, err := ctrl.NewManager(ctrl.GetConfigOrDie(), ctrl.Options{
		Scheme:         scheme,
		Metrics:        metricsserver.Options{BindAddress: metricsAddr},
		LeaderElection: false,
	})
	if err != nil {
		return fmt.Errorf("create manager: %w", err)
	}

	srv := apiserver.New(mgr.GetClient())
	httpSrv := &http.Server{Addr: listenAddr, Handler: srv.Handler()}

	if err := mgr.Add(&httpRunnable{httpSrv}); err != nil {
		return fmt.Errorf("add http runnable: %w", err)
	}

	ctrl.Log.Info("starting api server", "listen", listenAddr)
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
