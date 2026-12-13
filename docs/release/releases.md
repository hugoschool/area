# Releases

Releases are created automatically when a version tag is pushed.

## Creating a release

A release tag must follow the [Semantic Versioning](https://semver.org/) format and point to a commit that is already on `main` and whose workflows have published its images.

```sh
git switch main
git pull
git tag -a v1.0.0 -m "AREA v1.0.0"
git push origin v1.0.0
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

## Android application

The release attaches `area-vX.Y.Z.apk`, built from the same commit. It is debug-signed and can be installed directly on an Android device.
