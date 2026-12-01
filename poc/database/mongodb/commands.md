# Commands used for the MongoDB poc:

- Create your `.env` from the example: `cp .env.example .env`
- Launch the container: `docker compose up -d`
- Stop the container: `docker compose down`
- Stop the container and delete its data: `docker compose down -v`
- Access the docker logs for this container: `docker logs mongo --tail 100`
- Access mongosh in order to run JS queries: `docker exec -it mongo mongosh -u {MONGO_INITDB_ROOT_USERNAME} -p {MONGO_INITDB_ROOT_PASSWORD} --authenticationDatabase admin {MONGO_DATABASE}`
- Rebuild the init scripts if they are changed: `docker compose down -v` then `docker compose up -d`
- Test the time to setup 1000 users: `time python3 init-users.py 1000 | docker exec -i mongo mongosh --quiet -u {MONGO_INITDB_ROOT_USERNAME} -p {MONGO_INITDB_ROOT_PASSWORD} --authenticationDatabase admin {MONGO_DATABASE}`
- Test the time to setup 10000 posts: `time python3 init-posts.py 1000 10000 | docker exec -i mongo mongosh --quiet -u {MONGO_INITDB_ROOT_USERNAME} -p {MONGO_INITDB_ROOT_PASSWORD} --authenticationDatabase admin {MONGO_DATABASE}`
- Run the sample inserts: `docker exec -i mongo mongosh --quiet -u {MONGO_INITDB_ROOT_USERNAME} -p {MONGO_INITDB_ROOT_PASSWORD} --authenticationDatabase admin {MONGO_DATABASE} < create_values.js`
- Apply the updated schema: `docker exec -i mongo mongosh --quiet -u {MONGO_INITDB_ROOT_USERNAME} -p {MONGO_INITDB_ROOT_PASSWORD} --authenticationDatabase admin {MONGO_DATABASE} < alter_database.js`
- Backup the db: `docker exec -i mongo mongodump -u {MONGO_INITDB_ROOT_USERNAME} -p {MONGO_INITDB_ROOT_PASSWORD} --authenticationDatabase admin --db {MONGO_DATABASE} --archive > backup.archive`
- Restore a backup: `docker exec -i mongo mongorestore -u {MONGO_INITDB_ROOT_USERNAME} -p {MONGO_INITDB_ROOT_PASSWORD} --authenticationDatabase admin --archive < backup.archive`
