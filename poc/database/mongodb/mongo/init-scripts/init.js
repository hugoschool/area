db = db.getSiblingDB("app");

if (!db.getCollectionNames().includes("users")) {
    db.createCollection("users", {
        validator: {
            $jsonSchema: {
                bsonType: "object",
                title: "User",
                required: ["username", "created_at"],
                properties: {
                    username: { bsonType: "string", description: "username of the user" },
                    created_at: { bsonType: "date", description: "creation date of the user" },
                },
            },
        },
    });
}
db.users.createIndex({ username: 1 }, { unique: true });

if (!db.getCollectionNames().includes("posts")) {
    db.createCollection("posts", {
        validator: {
            $jsonSchema: {
                bsonType: "object",
                title: "Post",
                required: ["title", "content", "user_id"],
                properties: {
                    title: { bsonType: "string", description: "title of the post" },
                    content: { bsonType: "string", description: "content of the post" },
                    user_id: { bsonType: "number", description: "_id of the user who created the post" },
                },
            },
        },
    });
}
db.posts.createIndex({ user_id: 1 });
