# POC - MongoDB

MongoDB is a non-relational, document-oriented database. Data is stored as JSON-like documents (BSON) grouped in collections, instead of rows in tables.
It is widely used by high-traffic applications (eBay, EA, Toyota...), mainly for its flexibility and its horizontal scalability (sharding, replica sets).

## ORM integration

MongoDB is mostly used through ODMs (Object-Document Mappers):

- Javascript/Typescript: Mongoose, Prisma (MongoDB connector), Typegoose
- Python: MongoEngine, Beanie
- Go: official mongo-go-driver

## Ease of use

### Docker setup

Setting it up using docker was as simple as PostgreSQL, a simple [docker-compose.yml](docker-compose.yml) file.

The docker commands make it easy to test the database as well (refer to [commands.md](commands.md)).

Since there is no fixed schema, the "schema" of this POC is enforced with `$jsonSchema` validators on each collection, plus indexes (see [init.js](mongo/init-scripts/init.js)).

### Data migration

No "migrations" like SQL exist in MongoDB.

The [alter_database.js](alter_database.js) file instead backfills the existing documents (`description` for users, `nb_likes` for posts) in a single `updateMany` per collection, without deleting or rewriting anything else.
This takes **0.4s for the 11000 documents** of the POC.

### Backup

To make a backup, use `mongodump`, which stores the whole database in a binary archive (single file with `--archive`).

Restoring is done with `mongorestore`, which rebuilds documents **and indexes** (see [commands.md](commands.md)).

## Robustness

Locally, it takes me **5s to add 1000 users** and **46s to add 10000 posts**, one by one through `mongosh`.
However, MongoDB is built for batch writes, the 10000 posts should be inserted with `insertMany`.

Queries on the 10000 posts are fast:
- `countDocuments({})`: 2 ms
- `findOne` on the indexed `username`: 2 ms
- fetching all 10000 posts: 31 ms
- all posts of a given user (indexed `user_id`): 1 ms

## Conclusion

Overall, MongoDB is very easy to set up, has the easiest migration story of the three POCs (schemaless + one `updateMany` backfill) and is extremely fast as soon as writes are batched.

Schemas don't exist inside of MongoDB. You must create them yourself, inside your application or apply a `jsonSchema` directly in the collections.

The main problem is relational integrity: there is no foreign key and no join.
A post referencing a deleted user is never detected by the database, and "joins" are done app-side or with `$lookup` aggregations.

Its document model fits well with AREA's users and their automations, but the lack of enforced relations means the application has to guarantee consistency between users and their content.
It is to consider for the final version of the AREA.
