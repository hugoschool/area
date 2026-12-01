# POC - SQLite

SQLite is a relational database management system that uses SQL as its query language.
Unlike most database systems, it is embedded: the whole database lives in a single file on disk and there is no server process to run or configure.

It is the most deployed database engine in the world, found in browsers, phones and countless applications, which makes it an extremely battle-tested and reliable piece of software.

## ORM integration

- Javascript/Typescript: Prisma ORM, Drizzle ORM
- Python: SQLAlchemy, Django ORM
- Go: GORM

## Ease of use

### Docker setup

SQLite is quite simple and doesn't require an external server to be accessed.
The entire database is contained in a singular (or multiple, as you wish) `.db` file.

### Data migration

Altering the database is pretty simple, the [alter_database.sql](./alter_database.sql) file does the work pretty easily while not deleting any of the existing data.

### Backup

To make a backup, use `.backup` to create a copy of the `.db` file.
Restoring is just as simple, use `.restore` to restore from a copy.

Quite simple to use.

## Robustness

Locally, it takes **8s** to add 1000 users and **1m22s** to add 10000 posts, **one by one** (without transactions).

`SELECT * FROM users` or `SELECT * FROM posts` is instant.

## Conclusion

SQLite is a relational database that is very simple to set up, back up, and migrate: no server, a single `.db` file, and plain `ALTER TABLE` migrations that preserve existing data.

There are limits however to this approach, such as only one writer at a time and no network interface.

It might not fit AREA's server/client architecture, however, it's usually good for development.
