from sys import argv
from sys import stderr
def main():
    nb_users:int = 1000
    try:
        nb_users = int(argv[1])
    except IndexError as e:
        print(e, file=stderr)
    for i in range(nb_users):
        print(f"INSERT INTO app.users (name) VALUES (\'user{i}\');", file=stderr)

if __name__ == "__main__":
    main()
