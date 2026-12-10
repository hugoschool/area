# Docker images

Docker images for the **backend**, **frontend** and **mobile** are built by the `build-docker` job in each workflow.

They are then pushed to the GitHub Container Registry (`ghcr.io`):

- Backend: `ghcr.io/hugoschool/area-backend`
- Frontend: `ghcr.io/hugoschool/area-frontend`
- Mobile: `ghcr.io/hugoschool/area-mobile`

## Tags

There are 4 different levels of tags to the docker images:

- `latest`: the latest versionned tag
- `vX.Y.Z`: the container image linked to the tag
- `devel`: the latest main commit
- `sha`: the sha of the git commit that created the container image
