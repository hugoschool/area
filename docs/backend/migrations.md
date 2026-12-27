# Database migrations

The backend uses [golang-migrate](https://github.com/golang-migrate/migrate) to manage its PostgreSQL schema.

## How it works

- Migration files live in `backend/database/migrations/`.
- They are **embedded into the binary** with `go:embed` (see `backend/database/migrate.go`), so a new migration only takes effect after rebuilding/redeploying the backend.
- Migrations run **automatically on startup**: `database.Connect(cfg.Database.URL, cfg.Database.Options())` (called from `main.go` with the database configuration loaded by `config.Load`) applies all pending migrations before opening the GORM connection. There is no separate migrate command to run.

## Creating a migration

Create **two** files in `backend/database/migrations/`, following the `{version}_{name}.up.sql` / `{version}_{name}.down.sql` naming convention. Version numbers are zero-padded to 6 digits and must increase by 1 (XXXXXX is used here as an example):

```
backend/database/migrations/XXXXXX_add_services.up.sql
backend/database/migrations/XXXXXX_add_services.down.sql
```

- `{version}`: the next number after the highest existing one.
- `{name}`: a short snake_case description of the change.

### Up migration

Contains the schema change itself:

```sql
-- XXXXXX_add_services.up.sql
CREATE TABLE services (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
```

### Down migration

Must revert exactly what the up migration did, so a deployment can be rolled back:

```sql
-- XXXXXX_add_services.down.sql
DROP TABLE services;
```

## Rules

- **Never edit a migration that has been merged/applied.** If you need to change it, create a new migration on top.
- Every up migration must have a matching down migration.
- Keep migrations small and focused; one migration per logical change.
- Match the SQL style of existing migrations (uppercase keywords, 4-space indent).
- Since migrations are embedded, make sure the files compile into the build (`go build`)

## Testing locally

1. Start PostgreSQL from the repo root (requires a `.env` with `POSTGRES_USER`, `POSTGRES_PASSWORD`, `POSTGRES_DB`):

   ```sh
   docker compose up -d postgres
   ```

2. Run the backend with a `DATABASE_URL` pointing at it — it will apply migrations on boot:

   ```sh
   cd backend
   DATABASE_URL="postgres://user:password@localhost:5432/db" go run .
   ```

   Look for the log line `database: applied migrations, now at version N`.

3. To test the down migration, revert your database to the previous version manually (e.g. run the `down.sql` against the database with `psql`) and restart the backend.
