#!/usr/bin/env bash
# Forge benchmark suite.
#
# Runs against a live Minikube cluster with Forge installed (see the README /
# report for the install steps). Every number comes from a real measurement:
# real pods running the sample app, real requests through the NGINX Ingress and
# the gateway, and the gateway's own Prometheus counters. Hibernation is
# triggered by patching the status (this skips the idle timer only; the operator
# still does the real scale-down / delete and the real restore).
#
# Usage:
#   hack/benchmark.sh                 # all benchmarks
#   SAMPLES=20 hack/benchmark.sh      # more wake-latency samples
#
# Env:
#   PROFILE   minikube profile             (default: forge)
#   TAG       sample-app image tag         (default: the Helm release's image.tag)
#   N         environments to create       (default: 10, must equal maxActive)
#   SAMPLES   wake-latency samples per tier (default: 15)
set -uo pipefail

PROFILE=${PROFILE:-forge}
N=${N:-10}
SAMPLES=${SAMPLES:-15}
NS=forge-system
DOMAIN=dev.local
TAG=${TAG:-$(helm get values forge -n "$NS" -o json | python3 -c 'import json,sys; print(json.load(sys.stdin)["image"]["tag"])')}
IP=$(minikube -p "$PROFILE" ip)
RESULTS=$(mktemp)

# ── helpers ──────────────────────────────────────────────────────────────────
say()    { printf '\n=== %s\n' "$*"; }
info()   { printf '  - %s\n' "$*"; }
record() { printf '%s\t%s\n' "$1" "$2" | tee -a "$RESULTS" | sed 's/^/  RESULT  /'; }
now()    { date +%s.%N; }
elapsed() { python3 -c "print(f'{$(now) - $1:.2f}')"; }

# stats <numbers in seconds...> → "p50 / p95 / max"; STATS_MS=1 prints milliseconds
stats() { STATS_MS=${STATS_MS:-0} python3 - "$@" <<'PY'
import os, sys, statistics
v = sorted(float(x) for x in sys.argv[1:])
p = lambda q: v[min(len(v)-1, round(q*(len(v)-1)))]
f = (lambda x: f"{x*1000:.1f} ms") if os.environ["STATS_MS"] == "1" else (lambda x: f"{x:.2f} s")
print(f"p50 {f(statistics.median(v))}, p95 {f(p(0.95))}, max {f(v[-1])} (n={len(v)})")
PY
}

state() { kubectl get env "$1" -o jsonpath='{.status.lifecycleState}' 2>/dev/null; }

wait_state() { # env state timeout_s
  local end=$(( $(date +%s) + ${3:-120} ))
  while [ "$(date +%s)" -lt "$end" ]; do
    [ "$(state "$1")" = "$2" ] && return 0
    sleep 0.2
  done
  echo "TIMEOUT waiting for $1 -> $2 (is $(state "$1"))" >&2; return 1
}

hibernate() { # env WARM_HIBERNATED|DEEP_HIBERNATED — waits until the workload is really gone
  kubectl patch env "$1" --subresource=status --type=merge \
    -p "{\"status\":{\"lifecycleState\":\"$2\"}}" >/dev/null
  local ns=forge-$1 end=$(( $(date +%s) + 120 ))
  while [ "$(date +%s)" -lt "$end" ]; do
    local pods; pods=$(kubectl get pods -n "$ns" --no-headers 2>/dev/null | wc -l)
    if [ "$2" = DEEP_HIBERNATED ]; then
      [ "$pods" -eq 0 ] && ! kubectl get deploy "$1" -n "$ns" >/dev/null 2>&1 && return 0
    else
      [ "$pods" -eq 0 ] && return 0
    fi
    sleep 0.5
  done
  echo "TIMEOUT hibernating $1" >&2; return 1
}

create_env() { # name pr [priority]
  kubectl apply -f - >/dev/null <<EOF
apiVersion: forge.dev/v1alpha1
kind: Environment
metadata: {name: $1}
spec:
  repository: bench
  pullRequest: $2
  owner: bench
  image: {repository: forge-sampleapp, tag: "$TAG", port: 8080}
  lifecycle: {priority: ${3:-normal}}
EOF
}

get_url() { curl -s -o /dev/null -w '%{http_code} %{time_total}' --max-time 90 -H "Host: $1.$DOMAIN" "http://$IP/"; }

gw_metric() { # sum of a gateway metric line (name + optional label filter)
  curl -s "http://127.0.0.1:18081/metrics" | awk -v m="$1" '$1==m {s+=$2} END {print s+0}'
}

cleanup() {
  xargs kill <"$PF_PIDFILE" 2>/dev/null; rm -f "$PF_PIDFILE"
  kubectl delete env --all --wait=false >/dev/null 2>&1
  rm -f "$RESULTS"
}
trap cleanup EXIT

# Port-forwards: gateway metrics and the webhook. Preview traffic goes through
# the Ingress at $IP, the same path a reviewer's browser takes.
# Started in a subshell so they are not children of this script: a bare `wait`
# below must only wait for the benchmark's own jobs.
PF_PIDFILE=$(mktemp)
(kubectl port-forward -n "$NS" deploy/forge-gateway 18081:8081 >/dev/null 2>&1 & echo $! >>"$PF_PIDFILE")
(kubectl port-forward -n "$NS" svc/forge-webhook   18082:80   >/dev/null 2>&1 & echo $! >>"$PF_PIDFILE")
sleep 2

echo "Forge benchmarks — profile=$PROFILE ip=$IP tag=$TAG N=$N samples=$SAMPLES"
echo "Host: $(uname -sr), $(nproc) CPUs; node: $(kubectl get node -o jsonpath='{.items[0].status.capacity.cpu}') CPU"
kubectl delete env --all --wait=true --timeout=180s >/dev/null 2>&1

# ── B1 provisioning ──────────────────────────────────────────────────────────
say "B1 Provisioning: $N environments created at once, time until each is ACTIVE and serving"
T0=$(now)
for i in $(seq 1 "$N"); do create_env "bench-pr-$i" "$i" & done; wait
APPLY=$(elapsed "$T0")
declare -A ACTIVE_AT=()
end=$(( $(date +%s) + 300 ))
while [ "${#ACTIVE_AT[@]}" -lt "$N" ] && [ "$(date +%s)" -lt "$end" ]; do
  while read -r name st; do
    [ "$st" = ACTIVE ] && [ -z "${ACTIVE_AT[$name]:-}" ] && ACTIVE_AT[$name]=$(elapsed "$T0")
  done < <(kubectl get env -o custom-columns=N:.metadata.name,S:.status.lifecycleState --no-headers)
  sleep 0.5
done
info "$N Environment objects accepted by the API server in ${APPLY}s"
record "Provisioning, create to ACTIVE ($N at once)" "$(stats "${ACTIVE_AT[@]}")"
OK=0; for i in $(seq 1 "$N"); do [ "$(get_url "bench-pr-$i" | cut -d' ' -f1)" = 200 ] && OK=$((OK+1)); done
record "Environments serving HTTP 200 via Ingress + gateway" "$OK/$N"

# ── B2 hot path ──────────────────────────────────────────────────────────────
say "B2 Hot path: requests to an ACTIVE environment (Ingress -> gateway -> app)"
LAT=(); for _ in $(seq 1 200); do LAT+=("$(get_url bench-pr-1 | cut -d' ' -f2)"); done
record "Request latency, ACTIVE environment (200 sequential)" "$(STATS_MS=1 stats "${LAT[@]}")"
T0=$(now)
seq 1 1000 | xargs -P 20 -I{} curl -s -o /dev/null -H "Host: bench-pr-1.$DOMAIN" "http://$IP/"
record "Throughput, ACTIVE environment (1000 req, 20 concurrent)" "$(python3 -c "print(f'{1000/$(elapsed "$T0"):.0f} req/s')")"

# ── B3 capacity ──────────────────────────────────────────────────────────────
say "B3 Capacity: maxActive=$N is full; a normal env must wait, a high-priority env evicts"
create_env bench-pr-11 11 normal
sleep 20
active=$(kubectl get env -o jsonpath='{.items[*].status.lifecycleState}' | tr ' ' '\n' | grep -c '^ACTIVE$')
record "Normal-priority env #$((N+1)) after 20 s" "$(state bench-pr-11) ($(kubectl get env bench-pr-11 -o jsonpath='{.status.message}')); ACTIVE=$active/$N"
T0=$(now); create_env bench-pr-12 12 high
wait_state bench-pr-12 ACTIVE 120
T12=$(elapsed "$T0")
victim=$(kubectl get env -o custom-columns=N:.metadata.name,S:.status.lifecycleState --no-headers | awk '$2=="WARM_HIBERNATED"{print $1}' | xargs)
active=$(kubectl get env -o jsonpath='{.items[*].status.lifecycleState}' | tr ' ' '\n' | grep -c '^ACTIVE$')
record "High-priority env at full capacity" "ACTIVE in ${T12}s; evicted (warm): ${victim:-none}; ACTIVE=$active/$N; env #$((N+1)) still $(state bench-pr-11)"
kubectl delete env bench-pr-11 bench-pr-12 --wait=true --timeout=120s >/dev/null
for v in $victim; do
  curl -s -o /dev/null -H "Host: $v.$DOMAIN" "http://$IP/"   # wake it back up for B4
  wait_state "$v" ACTIVE 60
done

# ── B4 resource savings ──────────────────────────────────────────────────────
say "B4 Resources: $N environments ACTIVE vs WARM vs DEEP (metrics-server, 75 s settle per step)"
measure() { # label
  sleep 75
  local pods req_cpu req_mem objs use
  pods=$(for i in $(seq 1 "$N"); do kubectl get pods -n "forge-bench-pr-$i" --no-headers 2>/dev/null; done | wc -l)
  read -r req_cpu req_mem < <(for i in $(seq 1 "$N"); do kubectl get pods -n "forge-bench-pr-$i" -o json; done | python3 -c '
import json,sys
cpu=mem=0
dec=json.JSONDecoder(); s=sys.stdin.read().strip(); i=0
def q(v,mem):
    u={"m":1e-3,"Ki":1024,"Mi":1024**2,"Gi":1024**3}
    for k,f in u.items():
        if v.endswith(k): return float(v[:-len(k)])*f
    return float(v)
while i<len(s):
    o,j=dec.raw_decode(s,i); i=j
    while i<len(s) and s[i].isspace(): i+=1
    for p in o["items"]:
        for c in p["spec"]["containers"]:
            r=c.get("resources",{}).get("requests",{})
            cpu+=q(r.get("cpu","0"),0); mem+=q(r.get("memory","0"),1)
print(f"{cpu*1000:.0f}m {mem/1024**2:.0f}Mi")')
  objs=$(for i in $(seq 1 "$N"); do kubectl get deploy,rs,pods -n "forge-bench-pr-$i" --no-headers 2>/dev/null; done | wc -l)
  use=$(for i in $(seq 1 "$N"); do kubectl top pods -n "forge-bench-pr-$i" --no-headers 2>/dev/null; done |
        awk '{c+=$2; m+=$3} END {printf "%dm CPU, %dMi", c, m}')
  record "$1" "pods=$pods, requested=$req_cpu CPU / $req_mem, used=${use:-0m CPU, 0Mi}, deploy+rs+pod objects=$objs; node: $(kubectl top node --no-headers | awk '{print $2" CPU, "$4}')"
}
measure "$N environments ACTIVE"
for i in $(seq 1 "$N"); do hibernate "bench-pr-$i" WARM_HIBERNATED & done; wait
measure "$N environments WARM_HIBERNATED"
for i in $(seq 1 "$N"); do hibernate "bench-pr-$i" DEEP_HIBERNATED & done; wait
measure "$N environments DEEP_HIBERNATED"

# ── B5 backpressure ──────────────────────────────────────────────────────────
say "B5 Backpressure: 2 requests to each of $N deep-hibernated envs at once (limit: 3 restoring + 5 queued)"
W0=$(gw_metric 'forge_gateway_requests_total{outcome="woken"}')
CODES=$(for i in $(seq 1 "$N"); do for _ in 1 2; do (get_url "bench-pr-$i" | cut -d' ' -f1) & done; done; wait)
W1=$(gw_metric 'forge_gateway_requests_total{outcome="woken"}')
summary=$(echo "$CODES" | sort | uniq -c | awk '{printf "%s x%s, ", $2, $1}' | sed 's/, $//')
record "Responses to $((N*2)) requests across $N hibernated envs" "$summary; restorations=$(python3 -c "print(int($W1-$W0))")"
for i in $(seq 1 "$N"); do [ "$(state "bench-pr-$i")" = ACTIVE ] || curl -s -o /dev/null --max-time 90 -H "Host: bench-pr-$i.$DOMAIN" "http://$IP/"; done

# ── B6 coalescing ────────────────────────────────────────────────────────────
say "B6 Coalescing: 50 concurrent requests to one deep-hibernated env"
hibernate bench-pr-2 DEEP_HIBERNATED; sleep 2
W0=$(gw_metric 'forge_gateway_requests_total{outcome="woken"}')
CODES=$(for _ in $(seq 1 50); do (get_url bench-pr-2 | cut -d' ' -f1) & done; wait)
W1=$(gw_metric 'forge_gateway_requests_total{outcome="woken"}')
record "50 concurrent requests, one hibernated env" "restorations=$(python3 -c "print(int($W1-$W0))"); HTTP 200: $(echo "$CODES" | grep -c '^200$')/50"

# ── B7 wake latency ──────────────────────────────────────────────────────────
say "B7 Wake latency: first request to a hibernated env, $SAMPLES samples per tier"
for tier in WARM_HIBERNATED DEEP_HIBERNATED; do
  E2E=(); OP=(); WAKE_OUT=$(mktemp)
  for _ in $(seq 1 "$SAMPLES"); do
    hibernate bench-pr-3 "$tier"; sleep 2
    T0=$(now)
    get_url bench-pr-3 > "$WAKE_OUT" &
    wait_state bench-pr-3 ACTIVE 90 && OP+=("$(elapsed "$T0")")
    wait
    read -r code t < "$WAKE_OUT"
    [ "$code" = 200 ] && E2E+=("$t") || info "sample failed with HTTP $code"
  done
  record "Wake from $tier, user-visible (request to HTTP 200)" "$(stats "${E2E[@]}")"
  record "Wake from $tier, operator only (request to ACTIVE)" "$(stats "${OP[@]}")"
  rm -f "$WAKE_OUT"
done

# ── B8 predictive wake ───────────────────────────────────────────────────────
say "B8 Predictive wake: signed review_requested webhook, then the reviewer opens the link 10 s later"
SECRET=$(kubectl get secret forge-webhook-secret -n "$NS" -o jsonpath='{.data.secret}' | base64 -d)
PRED=()
for _ in $(seq 1 5); do
  hibernate bench-pr-4 DEEP_HIBERNATED; sleep 2
  body='{"action":"review_requested","number":4,"pull_request":{"number":4},"repository":{"full_name":"org/bench"}}'
  sig=$(printf '%s' "$body" | openssl dgst -sha256 -hmac "$SECRET" | awk '{print $2}')
  hc=$(curl -s -o /dev/null -w '%{http_code}' -X POST http://127.0.0.1:18082/webhook/github \
        -H "X-GitHub-Event: pull_request" -H "X-Hub-Signature-256: sha256=$sig" -d "$body")
  sleep 10
  read -r code t < <(get_url bench-pr-4)
  [ "$hc" = 204 ] && [ "$code" = 200 ] && PRED+=("$t") || info "sample failed: webhook $hc, request $code"
done
record "Deep wake with predictive webhook (request to HTTP 200)" "$(STATS_MS=1 stats "${PRED[@]}")"

# ── summary ──────────────────────────────────────────────────────────────────
say "Summary"
column -t -s $'\t' "$RESULTS"
