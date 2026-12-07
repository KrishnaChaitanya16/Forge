// Command sampleapp is the Forge demo application used for integration testing.
// It serves a simple HTML page and standard health/readiness endpoints so the
// operator's probes and the gateway's wake-on-request flow can be exercised
// against a real workload.
package main

import (
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"time"
)

func main() {
	port := flag.Int("port", 8080, "port to listen on")
	flag.Parse()

	mux := http.NewServeMux()
	mux.HandleFunc("/", homeHandler)
	mux.HandleFunc("/healthz", healthHandler)
	mux.HandleFunc("/readyz", readyHandler)
	mux.HandleFunc("/env", envHandler)

	addr := fmt.Sprintf(":%d", *port)
	log.Printf("sample-app listening on %s (hostname=%s)", addr, hostname())
	if err := http.ListenAndServe(addr, mux); err != nil {
		log.Fatal(err)
	}
}

func homeHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprintf(w, `<!DOCTYPE html>
<html>
<head><meta charset=utf-8><title>Forge Sample App</title>
<style>
body{font-family:sans-serif;max-width:600px;margin:60px auto;padding:0 16px;background:#f8fafc}
h1{color:#1e293b}
.badge{display:inline-block;padding:4px 10px;border-radius:6px;background:#22c55e;color:#fff;font-size:.8rem}
table{border-collapse:collapse;width:100%%}
td,th{padding:8px 12px;border:1px solid #e2e8f0;text-align:left}
th{background:#f1f5f9}
</style>
</head>
<body>
<h1>🔨 Forge Sample App <span class="badge">RUNNING</span></h1>
<p>This app exists to validate the Forge operator end-to-end. It exposes
<code>/healthz</code> and <code>/readyz</code> for Kubernetes probes, and
<code>/env</code> to inspect the pod's environment.</p>
<table>
  <tr><th>Field</th><th>Value</th></tr>
  <tr><td>Hostname</td><td>%s</td></tr>
  <tr><td>Time</td><td>%s</td></tr>
  <tr><td>PID</td><td>%d</td></tr>
</table>
</body></html>`,
		hostname(),
		time.Now().UTC().Format(time.RFC3339),
		os.Getpid(),
	)
}

func healthHandler(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	fmt.Fprintf(w, `{"status":"ok","time":"%s"}`, time.Now().UTC().Format(time.RFC3339))
}

func readyHandler(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	fmt.Fprintf(w, `{"status":"ready","time":"%s"}`, time.Now().UTC().Format(time.RFC3339))
}

func envHandler(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	for _, e := range os.Environ() {
		fmt.Fprintln(w, e)
	}
}

func hostname() string {
	h, _ := os.Hostname()
	return h
}
