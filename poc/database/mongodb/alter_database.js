db.users.updateMany({}, { $set: { description: "" } });
db.posts.updateMany({}, { $set: { nb_likes: 0 } });
