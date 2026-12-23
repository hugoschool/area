# Releases

Releases are created automatically when a version tag is pushed.

## Creating a release

A release tag must follow the [Semantic Versioning](https://semver.org/) format and point to a commit that is already on `main` and whose workflows have published its images.

```sh
git switch main
git pull
git tag -a v1.2.3 -m "AREA v1.2.3"
git push origin v1.2.3
```

Pushing the tag starts the [`Release`](../../.github/workflows/release.yml) workflow, which retags
the commit's docker images as `vX.Y.Z` and `latest`, then builds the installable Android application
and attaches it to the release then creates a GitHub Release that references the published images and
contains a changelog generated from the commits since the previous release.

No local build or Docker push is required.

> [!NOTE]
> Push the tag only after the main workflow for that commit has finished. The release workflow reuses the images published there instead of rebuilding them.

## Published images

The release workflow retags the images already published for the tagged commit:

- `ghcr.io/hugoschool/area-backend:vX.Y.Z`
- `ghcr.io/hugoschool/area-frontend:vX.Y.Z`
- `ghcr.io/hugoschool/area-mobile:vX.Y.Z`

All are also published as `latest`. The images are not rebuilt: the `vX.Y.Z` tags point to the same image as the commit SHA tag.

## Deploying a release

Release deployments use the manifests and script documented in the
[Kubernetes deployment guide](../deploy/kubernetes.md). From the repository root:

```sh
./k8s/scripts/deploy.sh vX.Y.Z
```

The script pulls the published `vX.Y.Z` images from GHCR and never builds images
locally or on the cluster. The same command redeploys any earlier published
release; see the [Kubernetes deployment guide](../deploy/kubernetes.md#update-roll-back-or-redeploy-an-earlier-release)
for redeployment, post-deployment checks and automatic rollback. For local
development, `./k8s/scripts/deploy.sh --local` builds and deploys the current
working tree instead; it is not a release deployment.

Running deployments report the release tag and embedded commit at `/version` and
in the frontend runtime configuration; see the [verification section](../deploy/kubernetes.md#verify).

## Android application

The release attaches `area-vX.Y.Z.apk`, built from the same commit. It is debug-signed and can be installed directly on an Android device.
