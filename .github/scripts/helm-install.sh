#!/bin/sh
# Installs and upgrades the chart on the cluster kubectl points at, with both example values files.
# The cluster must already have the image provost:ci. Run from the repository root.
set -eu
chart=charts/provost
image="--set image.repository=provost --set image.tag=ci --set image.pullPolicy=Never"

debug() {
  status=$?
  [ "$status" = 0 ] && return
  for ns in evaluation production; do
    echo "--- $ns"
    kubectl -n "$ns" get pods,jobs -o wide || true
    kubectl -n "$ns" get events --sort-by=.lastTimestamp | tail -30 || true
    kubectl -n "$ns" logs -l app.kubernetes.io/instance=provost --tail=20 --prefix || true
  done
}
trap debug EXIT

check_api() { # through the Service, as a client would
  for path in healthz readyz; do
    kubectl get --raw "/api/v1/namespaces/$1/services/provost:http/proxy/$path"
  done
}

echo "=== evaluation: one pod, bundled PostgreSQL, first admin"
kubectl create namespace evaluation
evaluation() {
  # shellcheck disable=SC2086
  helm "$1" provost $chart -n evaluation -f $chart/values-evaluation.example.yaml $image \
    --set postgresql.password=evaluation --set secrets.SECRET_KEY=0123456789abcdef01234567 \
    --set bootstrap.enabled=true --set bootstrap.email=admin@example.com --wait --timeout 5m
}
evaluation install
check_api evaluation
evaluation upgrade
check_api evaluation
helm uninstall provost -n evaluation --wait

echo "=== production: split API and workers, migration hook, external PostgreSQL and Secrets"
kubectl create namespace production
kubectl -n production create deployment db --image=postgres:16 --port=5432 --dry-run=client -o yaml |
  kubectl set env --local -f - POSTGRES_USER=provost POSTGRES_PASSWORD=production -o yaml |
  kubectl apply -f -
kubectl -n production expose deployment db
kubectl -n production rollout status deployment/db --timeout=3m
# The image restarts PostgreSQL once while it initialises: wait until it answers over the network.
for _ in $(seq 30); do
  kubectl -n production exec deployment/db -- pg_isready -h db -U provost && break
  sleep 2
done
kubectl -n production create secret generic provost-db \
  --from-literal=PROVOST_DATABASE_URL='postgres://provost:production@db:5432/provost?sslmode=disable'
kubectl -n production create secret generic provost-app \
  --from-literal=PROVOST_SECRET_KEY=0123456789abcdef01234567 --from-literal=PROVOST_SMTP_PASSWORD=unused
production() {
  # shellcheck disable=SC2086
  helm "$1" provost $chart -n production -f $chart/values-production.example.yaml $image --wait --timeout 5m
}
production install
check_api production
production upgrade
check_api production

# The database was ready before the install, so nothing should have crashed on the way.
kubectl -n production get pods
restarts=$(kubectl -n production get pods -l app.kubernetes.io/instance=provost \
  -o jsonpath='{range .items[*]}{.status.containerStatuses[0].restartCount}{"\n"}{end}' | sort -u)
[ "$restarts" = 0 ] || { echo "pods restarted: $restarts"; exit 1; }
kubectl -n production rollout status deployment/provost-worker --timeout=10s
echo "=== ok"
