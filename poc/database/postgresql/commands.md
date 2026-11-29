### Commands I used for the Postgres poc:

- Launch the container: ``docker compose up -d``
- Stop the container: `docker compose down`
- Access the docker logs for this container: `docker logs postgres --tail 100`
- Launch psql in order to run SQL queries: ``docker exec -it postgres psql -U {POSTGRES_USER} -d ${POSTGRES_DB}``
- Rebuild the init scripts if they are changed: ``docker volume rm postgresql_postgres_data`` then ``docker compose up --build -d``
- Test the time to setup 1000 users: `time python3 init-users.py 1000 | docker exec -i postgres psql -U {POSTGRES_USER} -d ${POSTGRES_DB}`
- Test the time to setup 10000 posts: `time python3 init-posts.py 1000 | docker exec -i postgres psql -U {POSTGRES_USER} -d ${POSTGRES_DB}`
- Backup the db: `docker exec -i postgres pg_dump -U {POSTGRES_USER} -d ${POSTGRES_DB} > dump.sql`