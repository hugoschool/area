# POC - PostgreSQL

PostgreSQL is a relational database management system that uses SQL as its query language. It is known for being very performant under heavy loads.
This database system is used by many renowned websites and applications, such as Reddit, Instagram, and Spotify to name only a few. With thousands of elements to touch upon each second, this is enough to prove that PostgreSQL is very performant.

## ORM integration

- Javascript/Typescript: Prisma ORM, Drizzle ORM
- Python: SQLAlchemy, Django ORM
- Go: GORM

<sup><sup>Since we aren't testing other languages as backend, it is unnecessary to talk about other their respective ORMs</sup></sup>

## Ease of use

### Docker setup

Setting it up using docker was pretty simple, and the current [docker-compose.yml](/docker-compose.yml) is not very furnished yet still works properly.

The docker commands make it easy to test the database as well (refer to [commands.md](/commands.md))

To set up the tables, I used the [init.sql](init.sql) file, which clearly defines all the tables at the beginning.

### Data migration

Altering the database is pretty simple, the [alter_database](\alter_database.sql) file does the work pretty easily while not deleting any of the existing data.

### Backup

To make a backup, use pg_dump to store the whole database state in a .sql file. The pg_restore utility allows the use of a dump file to restore the db to its previous state. Since the dump is a .sql file, it is possible to directly cat the file into psql (Cf [commands.md](/commands.md))

## Robustness

Locally, it takes me 1.9s to add 1000 users and 20.7s to add 10000 posts, one by one. `SELECT *` is instant.
I saw no performance issue while working with postgres.

## Conclusion

Overall, postgresql is a pretty intuitive db to use and we clearly won't have performance issues using it. It is to consider for the final version of the AREA
