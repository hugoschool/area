## Commands
 - To launch the sql shell: `docker exec -it mariadb-mariadb-1 mariadb -u root -p my_db` (must launch as root or else won't have permissions to executes queries)
 - To dump the whole db in a file `docker exec -it mariadb mariadb-dump --all-databases -u root > dump.sql`
 - To restore the db frop the dump `cat dump.sql | docker exec -i mariadb mariadb -u root my_db`
 - To alter the database: `cat alter_database.sql | docker exec -i mariadb mariadb -u root my_db`