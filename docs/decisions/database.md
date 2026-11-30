# Decisions - Database

This document talks about decisions we took concerning the stack for the database.

To evaluate different frameworks & languages, we have created small [POCs](../../poc/database).

## POCs

As a reminder, this is what needed to be done in the POCs.
Taken from the [README.md](../../poc/database/README.md) of the `poc/database` folder.

    ## Application creation

    Create a docker compose file to initialize and launch the DB.

    What will be stored in the database (**initial schema**):
    - User
    - ID
    - Username
    - Created at date

    - Posts
    - Title
    - Content of the post
    - What user created the post

    Create a script (**initial-users**) that creates X users using fake data and the initial schema. (1000 users if X is not specified)

    Create a script (**initial-posts**) that creates X posts using fake data and the initial schema. (10000 posts if X is not specified)

    Now add new data to the database tables / documents, here is the **updated schema**:
    - User
    - ID
    - Username
    - Description
    - Created at date

    - Posts
    - Title
    - Content of the post
    - Number of likes
    - What user created the post

## Comparative table

> [!NOTE]
> You can redirect yourself to the "result documents" by clicking on the name of each.

| Name                                                  | Relational / Non relational | Schema                                              | ORM integration                                                           | Ease of use                                          | Docker setup                                                                                | Data migration                                                                             | Backup                                                                         | Robustness                                                         |
| ----------------------------------------------------- | --------------------------- | --------------------------------------------------- | ------------------------------------------------------------------------- | ---------------------------------------------------- | ------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------ | ------------------------------------------------------------------------------ | ------------------------------------------------------------------ |
| [PostgreSQL](../../poc/database/postgresql/RESULT.md) | Relational                  | Obligated to setup a schema                         | Very complete                                                             | Easy to use if you know SQL                          | Very simple                                                                                 | Very simple using the `ALTER` keyword                                                      | Very easy using `pg_dump` & `pg_restore`                                       | Very robust, no performance issues were detected.      |
| [MariaDB](../../poc/database/mariadb/RESULT.md)       | Relational                  | Obligated to setup a schema                         | Very complete                                                             | Easy to use if you know SQL                          | Quite complicated                                                                           | Simple using the `ALTER` keyword                                                           | Very easy using `mariadb-dump` & inserting the `.sql` file directly in the CLI | Very robust, no performance issues were detected.      |
| [SQLite](../../poc/database/sqlite/RESULT.md)         | Relational                  | Obligated to setup a schema                         | Complete                                                                  | Easy to use if you know SQL                          | No docker needs to be setup, it can but it's not obligated. SQLite runs as a single file DB | Simple using the `ALTER` keyword                                                           | Very easy using `.dump` & `.restore`                                           | Robust, but not typically used in prod. More in local development. |
| [MongoDB](../../poc/database/mongodb/RESULT.md)       | Non relational              | An SQL-like schema can be setup using `$jsonSchema` | ORMs cannot be used with MongoDB, however lots of libraries are available | Not as simple and not as much documentation than SQL | Simple                                                                                      | No need for migrations, they are done automatically. It's more on the app-side to do this. | Using `mongodump` & `mongorestore`                                           | Very robust, no performance issues were detected. |

## Final choice

We have decided to go with **PostgreSQL**.

It was the **easiest to set up and use** of all the POCs.
It comes with excellent tooling (`pg_dump`/`pg_restore` for backups, simple `ALTER` migrations), a very complete ORM ecosystem that fits our Go/Gin backend (pgx, GORM, sqlc), great documentation and proven Docker / container orchestration.
The POCs showed **no performance issues**, and PostgreSQL is proven at very large scale by Reddit, Instagram or Spotify.

SQLite was discarded because it doesn't fit our server/client architecture (single writer, no network interface), and MongoDB because its lack of foreign keys and joins would force the application to guarantee data consistency itself. Lastly, MariaDB's setup was quite complex, but its tooling is robust since it is based on the reliable MySQL database.

Later on, we could think about using some graph-shaped databases for our workflows. Contenders can be Neo4j, PostgreSQL with Extensions and MongoDB.
