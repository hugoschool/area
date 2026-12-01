# Commands I used for the SQLite poc:

- Initialize the database (initial schema): `sqlite3 area.db < ./init.sql`
- Access the database to run SQL queries: `sqlite3 area.db`
- Test the time to setup 1000 users: `time python3 init-users.py 1000 | sqlite3 area.db`
- Test the time to setup 10000 posts: `time python3 init-posts.py 1000 10000 | sqlite3 area.db`
- Apply the updated schema: `sqlite3 area.db < ./alter_database.sql`
- Backup the db: SQLite stores the whole database in a single file, so backing up is just copying `area.db`.
  However it is more recommended to use the `.backup` command: `sqlite3 area.db ".backup backup.db"`
