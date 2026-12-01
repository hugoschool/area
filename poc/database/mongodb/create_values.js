db.users.insertOne({ username: 'user', created_at: new Date() });
db.posts.insertOne({ title: 'Nouveau post', content: 'blablabla', user_id: 1 });
