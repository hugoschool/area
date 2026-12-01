# POC - MariaDB

MariaDB is a relational database management system that uses SQL as its query language. It is inherited from the popular MySQL. It is used internally by Google, Mozila, and powers the Wikimedia foundation.

## ORM integration

- Javascript/Typescript: Prisma ORM, Mikro ORM
- Python: SQLAlchemy
- Go: GORM

<sup>Since we aren't testing other languages as backend, it is unnecessary to talk about other their respective ORMs</sup>

## Ease of use

### Docker setup

Setting it up using docker was pretty unintuitive when compared to postgresql. The init.sql file needed changes compared to the one used for postgres. Moreover, the docker needs the [.my.cnf](/.my.cnf) or else it will ask for a password.

The docker commands make it easy to test the database as well (refer to [commands.md](/commands.md))

To set up the tables, I used the [init.sql](init.sql) file, which clearly defines all the tables at the beginning.

### Data migration

Altering the database is pretty simple, the [alter_database](\alter_database.sql) file does the work pretty easily while not deleting any of the existing data.

### Backup

To make a backup, use mariadb-dump to store the whole database state in a .sql file.
The mariadb-backup utility with certain flags (--copy-back) allows the use of a dump file to restore the db to its previous state.
Since the dump is a .sql file, it is possible to directly cat the file into mariadb (Cf [commands.md](/commands.md))

## Robustness

Locally, it takes me 1.6s to add 1000 users and 18s to add 10000 posts, one by one. `SELECT *` is instant.
I saw no performance issue while working with mariadb.

## Conclusion

I found setting up mariadb pretty unintuitive and had quite a few issues while doing so. Its requirements to set a password, and the fact it doesn't use the same queries as postgres cost me a lot of time and confusion.
