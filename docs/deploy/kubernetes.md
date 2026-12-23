# Kubernetes deployment

The `k8s/` directory contains the Kubernetes manifests for a local deployment:

- a `postgres` StatefulSet with a persistent volume (single replica),
- two-replica `backend` and `frontend` Deployments,
- PodDisruptionBudgets for the backend and frontend,
- a single `area` Ingress exposing the web client and the API,
- an `area-config` ConfigMap, a `frontend-config` ConfigMap, and an `area-secrets` Secret.

The web client is reachable at [http://area.local](http://area.local) and the API
at [http://api.area.local](http://api.area.local).

## Prerequisites

- Docker
- `kubectl`
- `minikube`
- The `ingress` and `default-storageclass` minikube addons

## Configuration and secrets

Non-secret settings live in `k8s/configmap.yaml`:

- `PUBLIC_BASE_URL=http://api.area.local`
- `FRONTEND_URL=http://area.local`
- `CORS_ALLOWED_ORIGINS=http://area.local`
- the PostgreSQL user and database names,
- the optional OAuth client IDs,
- the per-process PostgreSQL pool limit (`DB_MAX_OPEN_CONNS`, default `20`, minimum `4`).

Secrets are never committed. Create the local secret file and fill in the values:

```sh
cp k8s/secret.env.example k8s/secret.env
```

Set at least `POSTGRES_PASSWORD` and `JWT_SECRET` in `k8s/secret.env`. The
`k8s/.gitignore` file prevents this file from being committed. Kustomize turns
it into the `area-secrets` Secret, and the pods consume configuration and
secrets through cluster objects only.

The frontend reads its API URL at runtime from `/config.js`, which is mounted
from the `frontend-config` ConfigMap over the default file built into the image:

```js
window.__AREA_CONFIG__ = {
    apiUrl: "http://api.area.local",
};
```

Changing the ConfigMap and restarting the frontend pod is enough to reconfigure
the client.

## Deploy

From the repository root:

```sh
chmod +x k8s/scripts/deploy.sh
./k8s/scripts/deploy.sh
```

The script:

1. starts minikube if needed;
2. enables the ingress addon;
3. builds the local images `area-backend:local` and `area-frontend:local` on every minikube node;
4. applies the manifests with `kubectl apply -k k8s`;
5. waits for the PostgreSQL, backend and frontend rollouts;
6. prints the required `/etc/hosts` entry.

Add the printed hostnames to your hosts file once:

```sh
echo "$(minikube ip) area.local api.area.local" | sudo tee -a /etc/hosts
```

## Verify

Check the cluster objects and pods:

```sh
kubectl -n area get pods,services,ingress,configmap,secret
kubectl -n area get endpoints backend frontend
```

Both Services should list multiple pod IPs, and requests are distributed across
ready replicas by the Services.

To verify that the API survives losing one replica:

```sh
pod="$(kubectl -n area get pods -l app=backend -o jsonpath='{.items[0].metadata.name}')"
kubectl -n area delete pod "$pod" --wait=false
for _ in $(seq 1 30); do
  curl -fsS --max-time 1 http://api.area.local/health >/dev/null
  sleep 0.2
done
kubectl -n area rollout status deployment/backend --timeout=180s
```

Check the entry points:

```sh
curl http://api.area.local/health
# {"status":"ok","database":"ok"}

curl http://api.area.local/ping
# pong

curl -I http://area.local/
# HTTP/1.1 200 OK
```

Then open [http://area.local](http://area.local) in a browser and register an
account to confirm that the web client reaches the API and the database through
the cluster services.

## Replicas and background work

The backend and frontend Deployments run two replicas by default. On a
multi-node minikube cluster (`minikube start --nodes=3`), the deploy script
builds the images on every node, and the topology spread constraints prefer to
place replicas on different nodes. If an existing profile was created without
CNI, recreate it (`minikube delete && minikube start --nodes=3`) before adding
nodes.

Scale them by editing `replicas` in `k8s/backend.yaml` or `k8s/frontend.yaml`,
or temporarily with:

```sh
kubectl -n area scale deployment/backend --replicas=3
```

Keep PostgreSQL at one replica: the StatefulSet uses a `ReadWriteOnce` volume
and has no replication configured.

The HTTP API is stateless: tokens and OAuth state cookies are signed with the
shared `JWT_SECRET`, and all data lives in PostgreSQL. Background workflow work
is coordinated through the database:

- each run is atomically claimed by one worker and holds a lease renewed while
  it executes; expired leases are failed after about 30 seconds,
- timer scheduling and event purging run only on the replica holding a
  PostgreSQL advisory lock, with another replica taking over if it stops,
- workflow edits and runs are serialized across replicas with advisory locks.

Total PostgreSQL connections are roughly `replicas × DB_MAX_OPEN_CONNS` (plus
migration connections), so keep the product below PostgreSQL's
`max_connections`.

When upgrading from a single-replica backend without leases, stop workflow
activity or scale `deployment/backend` to zero once before applying the new
manifests, then scale it back up. Old pods do not renew leases.

## Update or redeploy

Rebuild the images and reapply the manifests:

```sh
./k8s/scripts/deploy.sh
```

When changing the ConfigMap or secrets, reapply and restart the affected pods so
they pick up the new environment:

```sh
kubectl apply -k k8s
kubectl -n area rollout restart deployment/backend deployment/frontend
kubectl -n area rollout status deployment/backend deployment/frontend
```

## Troubleshooting

Start by checking the state of the resources and recent events:

```sh
kubectl -n area get pods,services,ingress,pvc
kubectl -n area get events --sort-by=.lastTimestamp
```

- **A pod is not ready or is in `CrashLoopBackOff`**: inspect its description and
  logs, including the previous container when it restarted:
  ```sh
  kubectl -n area describe pod <pod-name>
  kubectl -n area logs <pod-name> --previous
  ```
- **`ErrImageNeverPull` or `ImagePullBackOff`**: the local images are missing in
  minikube. Rebuild them with `./k8s/scripts/deploy.sh` and verify they are
  present with `minikube image ls | grep area-`.
- **Backend or PostgreSQL fails to start**: verify `k8s/secret.env` exists and
  contains non-empty `POSTGRES_PASSWORD` and `JWT_SECRET` values, then reapply
  with `kubectl apply -k k8s`. Check the init container and database logs with:
  ```sh
  kubectl -n area logs deployment/backend -c wait-for-postgres
  kubectl -n area logs statefulset/postgres
  ```
  If the PostgreSQL password changed after the PVC was initialized, the existing
  database keeps the old password: delete the namespace (or the
  `postgres-data-postgres-0` PVC) and redeploy.
- **`area.local` or `api.area.local` does not resolve or returns `404`**:
  verify the hosts entry matches `minikube ip`, confirm the ingress has an
  address, and check the ingress controller:
  ```sh
  kubectl -n area get ingress
  kubectl -n ingress-nginx get pods
  kubectl -n ingress-nginx get svc ingress-nginx-controller
  ```
  You can also test the routing without changing `/etc/hosts`:
  ```sh
  curl --resolve area.local:80:$(minikube ip) http://area.local/
  curl --resolve api.area.local:80:$(minikube ip) http://api.area.local/health
  ```
- **The web client talks to the wrong API URL**: check the runtime config served
  to the browser and make sure the ConfigMap was reapplied and the frontend was
  restarted:
  ```sh
  curl http://area.local/config.js
  kubectl apply -k k8s
  kubectl -n area rollout restart deployment/frontend
  ```
  A URL saved in the browser's “Server settings” overrides the cluster config;
  reset it from that page.
- **`kubectl apply -k k8s` fails because `secret.env` is missing**: create it
  from `k8s/secret.env.example` and fill in the values before applying.

## Diagnose a deliberately broken component

This walkthrough introduces a broken backend configuration and inspects it with
the cluster command line.

Break the backend database connection (the init container still succeeds, then
the backend container exits during startup):

```sh
kubectl -n area set env deployment/backend \
  DATABASE_URL="postgres://broken:broken@postgres:5432/broken?sslmode=disable"
```

Observe the diagnosis with `kubectl`:

```sh
# The backend pod is restarting / in CrashLoopBackOff.
kubectl -n area get pods -l app=backend

# See why the pod is failing and which containers ran.
kubectl -n area describe pod -l app=backend

# Read the previous container logs.
kubectl -n area logs deployment/backend --previous

# Inspect recent cluster events.
kubectl -n area get events --sort-by=.lastTimestamp
```

The logs show that the migration/startup cannot connect to the database, and
the pod events show repeated container restarts. Restore the configured
manifest and rollout:

```sh
kubectl apply -k k8s
kubectl -n area rollout status deployment/backend
```

Verify recovery:

```sh
kubectl -n area get pods -l app=backend
curl http://api.area.local/ping
```

## Teardown

Delete the Kubernetes resources while keeping minikube running:

```sh
kubectl delete -k k8s
```

Delete the namespace explicitly if needed (this also removes the PostgreSQL PVC):

```sh
kubectl delete namespace area
```

Stop the local cluster:

```sh
minikube stop
```
