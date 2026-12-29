# Building

This document explains how to build and run every part of the AREA project.

## Local

### Prerequisites

- [Go](https://go.dev) `>= 1.26` (backend)
- [Node.js](https://nodejs.org) (frontend, mobile)
- [pnpm](https://pnpm.io) (frontend, mobile)
- [Android Studio](https://developer.android.com/studio) with the Android SDK (mobile, Android only)

### Configuration

The database credentials are read from a `.env` file at the root of the repository.

Copy the example and fill in the values:

```sh
cp .env.example .env
```

### Starting the database

Make sure your PostgreSQL database is up when launching the backend.

I recommend still using docker to at least launch the database.
If you wish to use docker for it, you can run at the root of the repository:

```sh
docker compose up -d postgres
```

### Backend

Copy (or symlink) the `.env` file created previously inside the `backend` directory:

```sh
# Complete copy of the environment variables
cp .env backend/.env

# Symlink (keeps a link between the current "root" env vars and the backend ones)
ln -s ../.env backend/.env
```

From the `backend/` directory:

```sh
# Download the dependencies
go mod download

# Run the backend (development)
go run .

# Build a binary
go build .
./backend
```

The server listens on the port defined by the `PORT` environment variable, `8080` by default.

The OpenAPI specification is served by Swagger UI at `/docs`.

#### Tests

Backend tests need the PostgreSQL database started above. From the `backend/`
directory, run them with `TEST_DATABASE_URL` matching the credentials from your
`.env`:

```sh
TEST_DATABASE_URL="postgres://user:password@localhost:5432/db?sslmode=disable" go test ./...
```

To generate a coverage report locally, use the same flags as CI:

```sh
TEST_DATABASE_URL="postgres://user:password@localhost:5432/db?sslmode=disable" \
  go test -covermode=atomic -coverprofile=coverage.out \
  -coverpkg=./admin/...,./buildinfo/...,./config/...,./connectors/...,./database/...,./identity/...,./models/...,./oauth/...,./oidc/...,./providers/...,./routes/...,./workflow/... \
  ./...
go tool cover -func=coverage.out
go tool cover -html=coverage.out -o coverage.html
```

The CI test job publishes the summary in the GitHub Actions job summary.

### Frontend

From the `frontend/` directory:

```sh
# Install the dependencies
pnpm install

# Run the frontend (development)
pnpm dev

# Build for production
pnpm build

# Run the production build
pnpm start

# Check TypeScript types (includes React Router type generation)
pnpm typecheck

# Check formatting and lint rules
pnpm biome ci
```

The development server runs on [http://localhost:5173](http://localhost:5173) by default.

The clients use `http://localhost:8080` as the default backend URL. It can be overridden at build time with the `VITE_API_URL` environment variable, and users can change it at runtime from the "Server settings" page.

#### Tests

From the `frontend/` directory:

```sh
# Run the tests
pnpm test

# Run the tests in watch mode
pnpm test:watch

# Run the tests and generate a coverage report in coverage/
pnpm test:coverage
```

### Mobile

All commands are run from the `frontend/` directory.

```sh
# Build the frontend first: Capacitor uses build/client as its web assets
pnpm build

# Sync the web assets and plugins into the native project
npx cap sync android

# Open the native project in Android Studio to build and run on a device/emulator
npx cap open android
```

Alternatively, build the Android APK from the command line:

```sh
cd android
./gradlew assembleDebug
```

The resulting APK is located in `android/app/build/outputs/apk/debug/`.

> [!NOTE]
> On a physical device, `localhost` refers to the device itself. Use the "Server settings" page to enter the address of the machine running the backend (for example `http://192.168.1.10:8080`).

> [!NOTE]
> After any change to the frontend code, run `pnpm build && npx cap sync android` again to update the native project.

## Docker

The whole project can be built and run with Docker using [Docker Compose](https://docs.docker.com/compose/).
This is a local development setup that builds local images; release deployments pull
published images as described in [Releases](./release/releases.md). To deploy the
current working tree to minikube, use `./k8s/scripts/deploy.sh --local`; see the
[Kubernetes deployment guide](./deploy/kubernetes.md).

### Prerequisites

- Docker Engine
- Docker Compose plugin

### Configuration

The database credentials are read from a `.env` file at the root of the repository.

Copy the example and fill in the values:

```sh
cp .env.example .env
```

### Running

From the root of the repository:

```sh
docker compose up --build
```

Once everything is up:

- the frontend is available at [http://localhost:3000](http://localhost:3000)
- the backend is available at [http://localhost:8080](http://localhost:8080)
- the database is reachable on `localhost:5432`
- the mobile debug APK is served at [http://localhost:3001](http://localhost:3001)
