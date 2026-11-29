### Commands I used for the Postgres poc:

- Launch the container: ``docker compose up -d``
- Stop the container: `docker compose down`
- Access the docker logs for this container: `docker logs postgres --tail 100`
- Launch psql in order to run SQL queries: ``docker exec -it postgres psql -U {POSTGRES_USER} -d ${POSTGRES_DB}``
- Rebuild the init scripts if they are changed: ``docker volume rm postgresql_postgres_data`` then ``docker compose up --build -d``