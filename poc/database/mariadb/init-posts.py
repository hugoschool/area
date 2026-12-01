from sys import argv
from sys import stderr
from random import randint
def main():
    nb_users:int = 0
    try:
        nb_users = int(argv[1])
    except IndexError as e:
        print("number of current users not provided", file=stderr)
        return 1
    nb_posts: int = 10000
    try:
        nb_posts = int(argv[2])
    except IndexError:
        print("number of posts to create not provided, defaulting to 10k", file=stderr)
    for i in range(nb_posts):
        print(f"INSERT INTO app.posts (title, content, user_id) VALUES (\'caca\', \'new to SQL, teach me the basis\', {randint(1, nb_users)});")

if __name__ == "__main__":
    main()