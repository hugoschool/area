# Kubernetes deployment

The `k8s/` directory contains the Kubernetes manifests for a local deployment:

- a `postgres` StatefulSet with a persistent volume (single replica),
- two-replica `backend` and `frontend` Deployments,
- PodDisruptionBudgets for the backend and frontend,
- a single `area` Ingress exposing the web client and the API,
- an `area-config` ConfigMap, a `frontend-config` ConfigMap, and an `area-secrets` Secret.

The web client is reachable at [http://area.local](http://area.local) and the API
at [http://api.area.local](http://api.area.local).

Release deployments pull published images from `ghcr.io` and never build images.
The explicit `--local` mode builds the current working tree on minikube and deploys
it with local image tags.

## Prerequisites

- Docker
- `kubectl`
- `minikube`
- `curl`, `git`, and `jq`
- The `ingress` and `default-storageclass` minikube addons

## Configuration and secrets

Non-secret settings live in `k8s/configmap.yaml`:

- `PUBLIC_BASE_URL=http://api.area.local`
- `FRONTEND_URL=http://area.local`
- `CORS_ALLOWED_ORIGINS=http://area.local`
- the PostgreSQL user and database names,
- the optional OAuth client IDs for the built-in providers (GitHub, Google, Discord) and
  optional Discord API/Gateway URLs; see the respective provider pages in
  [`docs/backend/providers/`](../backend/providers/README.md) for scopes, callbacks and bot setup,
- the per-process PostgreSQL pool limit (`DB_MAX_OPEN_CONNS`, default `20`, minimum `4`;
  the effective minimum is `4 + configured event sources` because each configured
  provider event source reserves one additional long-lived leader connection),
- the `APP_VERSION` placeholder, which the deploy script sets to the selected release tag
  (or `local-<short-sha>[-dirty]` in `--local` mode).

Secrets are never committed. Create the local secret file and fill in the values:

```sh
cp k8s/secret.env.example k8s/secret.env
```

Set at least `POSTGRES_PASSWORD` and `JWT_SECRET` in `k8s/secret.env`. For Discord
workflows also set `OAUTH_DISCORD_CLIENT_SECRET` and `DISCORD_BOT_TOKEN` and invite
the bot with `permissions=68672`; see the
[Discord provider guide](../backend/providers/discord.md) for permissions, intents,
linking and bot-install behaviour. The `k8s/.gitignore` file prevents this file
from being committed. Kustomize turns it into the `area-secrets` Secret, and the
pods consume configuration and secrets through cluster objects only.

The frontend reads its API URL at runtime from `/config.js`, which is mounted
from the `frontend-config` ConfigMap over the default file built into the image:

```js
window.__AREA_CONFIG__ = {
    apiUrl: "http://api.area.local",
    version: "vX.Y.Z",
    commit: "<release commit SHA>",
};
```

Changing the ConfigMap is not done by editing a single pod: edit the manifests or
secret file, then rerun `./k8s/scripts/deploy.sh <current-release-tag>` (or
`./k8s/scripts/deploy.sh --local` for local images). Passing no tag deploys the
latest GitHub release, which may differ from the currently deployed release. The
deploy script snapshots the live ConfigMaps, Secret, Deployments, PostgreSQL
StatefulSet, Services, Ingress and PodDisruptionBudgets before applying a new
version, restores that snapshot on rollback, and sets `version` and `commit`
(and the backend's `APP_VERSION`) to match the deployed version. The `"dev"` values
committed in the manifests are only development placeholders.

## Deploy

From the repository root:

```sh
./k8s/scripts/deploy.sh vX.Y.Z
```

Pass any published release tag; without a tag the script uses the latest GitHub release.
The script:

1. starts minikube if needed;
2. enables the ingress addon;
3. resolves the release tag to its 40-character commit SHA;
4. snapshots the currently deployed backend/frontend Deployments, PostgreSQL
   StatefulSet, Services, Ingress, PodDisruptionBudgets, `area-config` and
   `frontend-config` ConfigMaps, and `area-secrets` Secret into a private temporary
   directory;
5. renders and applies the manifests with the published
   `ghcr.io/hugoschool/area-backend:<tag>` and
   `ghcr.io/hugoschool/area-frontend:<tag>` images and matching release/commit
   metadata;
6. waits for the PostgreSQL, backend and frontend rollouts;
7. runs a post-deployment check through the ingress: `/version` must report the release
   tag and commit, `/ping` must answer `pong`, `/catalog` must answer, `/config.js` must
   carry the matching version/commit, and the web client must answer at `area.local`;
8. on a failed rollout or check, stops the attempt and, when a previous version is
   recorded, restores the previous live ConfigMaps and Secret first, then the
   cluster resources and workloads, verifies the previous version and records the rollback;
9. if no previous version is recorded, scales the failed workloads to zero, clears
   their release metadata and records the failure without rollback;
10. appends the result to the `area-deploy-history` ConfigMap.

Release deployments never build an image locally or on the cluster: pods pull the
published images from GHCR. If no previous version is recorded, a failed deployment
is scaled down and recorded as failed without rollback.

To build and deploy the current repository state instead (local development only):

```sh
./k8s/scripts/deploy.sh --local
```

`--local` computes version `local-<short-sha>` (with `-dirty` when the working tree
differs from HEAD) and builds unique tags `area-backend:local-...-<build-stamp>` and
`area-frontend:local-...-<build-stamp>` from the working tree on every minikube node
with `minikube image build --all`. The backend build receives
`build-arg=COMMIT_SHA=$(git rev-parse HEAD)`, so `/version` reports the local version
and HEAD commit. The script verifies the built tags exist on every node before
applying manifests with `imagePullPolicy: Never`. It then runs the same rollout,
post-deploy check, snapshot rollback and history logic as a release deployment; the
unique tags keep the previous local image available for snapshot rollback. Local
versions are not release tags and the local images are not published.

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

Check the entry points. The backend image embeds the commit SHA it was built from
at build time; the deploy script sets its `APP_VERSION` to the deployed release tag
and exposes both in the frontend runtime `config.js`:

```sh
curl http://api.area.local/health
# {"status":"ok","database":"ok"}

curl http://api.area.local/version
# {"version":"vX.Y.Z","commit":"<release commit SHA>"}

curl http://api.area.local/ping
# pong

curl http://area.local/config.js
# window.__AREA_CONFIG__ = {
#     apiUrl: "http://api.area.local",
#     version: "vX.Y.Z",
#     commit: "<release commit SHA>",
# }

curl -I http://area.local/
# HTTP/1.1 200 OK
```

Check the deployment history:

```sh
kubectl -n area get configmap area-deploy-history -o jsonpath='{.data.history}'
```

Then open [http://area.local](http://area.local) in a browser and register an
account to confirm that the web client reaches the API and the database through
the cluster services.

## Replicas and background work

The backend and frontend Deployments run two replicas by default. Published images
are pulled from GHCR by each minikube node, so no image build step is needed on any
node. On a multi-node minikube cluster (`minikube start --nodes=3`), the topology
spread constraints prefer to place replicas on different nodes. If an existing
profile was created without CNI, recreate it (`minikube delete && minikube start --nodes=3`)
before adding nodes.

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
- provider event sources connect only on the replica holding their per-provider
  advisory lock, while each replica runs an outbox worker claiming rows with
  leases; see the [provider-events guide](../backend/workflows/provider-events.md),
- workflow edits and runs are serialized across replicas with advisory locks.

Total PostgreSQL connections are roughly `replicas × DB_MAX_OPEN_CONNS` (plus
migration connections), so keep the product below PostgreSQL's
`max_connections`.

When upgrading from a single-replica backend without leases, stop workflow
activity or scale `deployment/backend` to zero once before applying the new
manifests, then scale it back up. Old pods do not renew leases.

## Update, roll back or redeploy an earlier release

Fetch the release tags and redeploy any published release with one command:

```sh
git fetch --tags origin
./k8s/scripts/deploy.sh vX.Y.Z
```

The script pulls the published `vX.Y.Z` images for that tag, sets the matching
version/commit metadata, verifies the running product and rolls back automatically
if it fails. Changing the tag selects any other release.
If the tag is only available remotely, the script resolves it with `git ls-remote`;
you can also pass `EXPECTED_COMMIT=<sha>` explicitly.

Rollback restores the snapshot of ConfigMaps, Secret, cluster resources and workloads
captured before the failed deployment, then verifies the previous version; it does not
just change the image tags. PostgreSQL PVC data is not rolled back. If the snapshot is
unavailable and the previous version is a published release tag, the script falls back
to re-rendering that release from current manifests and warns. A previous `--local`
deployment has no re-render fallback and requires its snapshot.

Inspect deployments and rollbacks:

```sh
kubectl -n area get configmap area-deploy-history -o jsonpath='{.data.history}'
```

When changing configuration or secrets, edit the files and rerun `./k8s/scripts/deploy.sh <current-release-tag>`
or `./k8s/scripts/deploy.sh --local` for the working tree. It reapplies the configuration with the
pinned release images (or local images) and updates the pod-template deployment annotation, which triggers a
rollout. Do not use `kubectl apply -k k8s` for a release deployment: the committed
manifests default to the unpinned `latest` images and placeholder `dev` metadata.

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
- **`ErrImagePull` or `ImagePullBackOff`**: the published image tag is missing or
  the node cannot reach `ghcr.io`. Inspect the pod events, confirm the release tag
  exists in GHCR, then rerun `./k8s/scripts/deploy.sh <tag>`. Do not rebuild local images for a
  release deployment.
- **Private GHCR packages require credentials**: verify the packages are public
  first. If they are private, create a pull secret and attach it to the workloads,
  then redeploy:
  ```sh
  kubectl -n area create secret docker-registry ghcr-pull \
    --docker-server=ghcr.io \
    --docker-username=<github-user> \
    --docker-password=<github-token>
  kubectl -n area patch deployment backend frontend \
    -p '{"spec":{"template":{"spec":{"imagePullSecrets":[{"name":"ghcr-pull"}]}}}}'
  ```
- **Deployment failed and rolled back**: inspect the deployment history and the failed
  pods before retrying:
  ```sh
  kubectl -n area get configmap area-deploy-history -o jsonpath='{.data.history}'
  kubectl -n area describe pod <pod-name>
  kubectl -n area logs <pod-name> --previous
  ```
  The script restores the previous live cluster resources snapshot
  automatically. If this was the first deployment, the failed workloads are scaled to
  zero and no rollback target exists. Retry with a valid/fixed release tag.
- **Backend or PostgreSQL fails to start**: verify `k8s/secret.env` exists and
  contains non-empty `POSTGRES_PASSWORD` and `JWT_SECRET` values, then redeploy
  with `./k8s/scripts/deploy.sh <current-release-tag>` to reapply configuration with
  the pinned release images (or `./k8s/scripts/deploy.sh --local` to rebuild and
  deploy the working tree). Check the init container and database logs with:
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
- **The web client talks to the wrong API URL**: edit
  `k8s/frontend-config-configmap.yaml` (or inspect the live ConfigMap), deploy the
  current release again with `./k8s/scripts/deploy.sh <current-release-tag>` (or `--local`), and
  verify the served runtime config:
  ```sh
  ./k8s/scripts/deploy.sh <current-release-tag>
  curl http://area.local/config.js
  ```
  A URL saved in the browser's “Server settings” overrides the cluster config;
  reset it from that page.
- **`deploy.sh` or `kubectl kustomize k8s` fails because `secret.env` is missing**:
  create it from `k8s/secret.env.example` and fill in the values before deploying or
  rendering the manifests.

## Test automatic rollback

To exercise the post-deploy check without publishing a broken image, deploy a valid
release with a deliberately wrong expected commit:

```sh
EXPECTED_COMMIT=0000000000000000000000000000000000000000 ./k8s/scripts/deploy.sh vX.Y.Z
```

The rollout succeeds, the version/commit check fails, and the script automatically
restores the previous snapshot and records the failure and rollback. Inspect:

```sh
kubectl -n area get configmap area-deploy-history -o jsonpath='{.data.history}'
curl http://api.area.local/version
```

For a full broken-release test, tag a commit whose published image fails startup or
reports the wrong version, deploy that tag, and use the same history command. A
nonexistent tag fails during preflight and is never deployed.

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
the pod events show repeated container restarts. Restore the previously deployed
release with its tag (recorded in `area-deploy-history` and the deployment
annotations):

```sh
./k8s/scripts/deploy.sh <current-release-tag>
```

If the broken component was deployed with `--local`, rerun `./k8s/scripts/deploy.sh --local` after
fixing the working tree instead.

Verify recovery:

```sh
kubectl -n area get pods -l app=backend
curl http://api.area.local/ping
curl http://api.area.local/version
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
