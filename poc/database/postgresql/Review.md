### Review for Postgres
PostgreSQL is a relational database management system that uses SQL as its query language. It is known for being very performant under heavy loads.
This database system is used by many renowned websites and applications, such as Reddit, Instagram, and Spotify to name only a few. With thousands of elements to touch upon each second, this is enough to prove that PostgreSQL is very performant.
Locally, it takes me 4s to add 1000 users and 26s to add 10000 posts, one by one. `SELECT *` is instant

Setting it up using docker was pretty simple, and the current ./docker-compose.yml is not very furnished yet still works properly.

Altering the database is pretty simple, the `./alter_database.sql` file does the work pretty easily.

Since it is relational, the `user_id` field in the *app.posts* table is under a constraint where the id must correspond to a true player's id.

I set it up using the `init.sql` file, which clearly defines all the tables at the beginning, and made the setup pretty easy

Overall, postgresql is a pretty intuitive db to use and we clearly won't have performance issues using it. It is to consider for the final version of the AREA