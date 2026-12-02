# Decisions - Backend

This document talks about decisions we took concerning the stack for the backend.

To evaluate different frameworks & languages, we have created small [POCs](../../poc/backend).

## POCs

As a reminder, this is what needed to be done in the POCs.
Taken from the [README.md](../../poc/backend/README.md) of the `poc/backend` folder.

    ## Application creation

    Make your backend run depend on the `PORT` environment variable, with by default port 3000.

    Routes that must be done:
    - `GET /ping`:
    - Must always have a status code of 200
    - Return, as plain text, "ok"
    - `POST /login`:
    - Must always have a status code of 200
    - Generate a JWT token for the following payload: `{ "time": <current unix timestamp> }`
        - The secret for the JWT must be coming from the `JWT_SECRET` environment variable
    - Return, as JSON, `{ "token": <GENERATED JWT TOKEN> }`

    Create the OpenAPI specification for both of these routes, and create a `/docs` route to display the Swagger UI.

    ## Load testing

    In this folder, you will find a `load-testing.js` file.

    To use it, you must use [k6](https://k6.io).

    ```sh
    k6 run load-testing.js
    ```

    By default, there are 10000 concurrent users.

    You can specify the amount of users to use the service:
    ```sh
    k6 run load-testing.js -e USERS_AMOUNT=50000
    ```

## Comparative table

> [!NOTE]
> You can redirect yourself to the "result documents" by clicking on the name of each.

| Name                                                 | Ease of use                            | Idle usage                     | Under load usage                 | Max concurrent users load testing       | OpenAPI & Swagger support                                 | Release date                    | Security incidents                       |
| ---------------------------------------------------- | -------------------------------------- | ------------------------------ | -------------------------------- | --------------------------------------- | --------------------------------------------------------- | ------------------------------- | ---------------------------------------- |
| [Go/Gin](../../poc/backend/go-gin/RESULT.md)         | Very simple                            | **32 - 70MB** RAM, **0%** CPU  | **250-300 MB** RAM, **130%** CPU | Max **40000** users                     | Easy                                                      | Start of 2026, still maintained | None on the major we're using            |
| [PY/FastAPI](../../poc/backend/py-fastapi/RESULT.md) | Simple, except for execution           | **50 - 70MB** RAM, **0%** CPU  | **150-200 MB** RAM, **99%** CPU  | Max **5000** users (see RESULT.md file) | Easy, built into the library                              | November 2026, still maintained | November 2026, new release the day after |
| [TS/Express](../../poc/backend/ts-express/RESULT.md) | Very simple                            | **80 - 90MB** RAM, **0%** CPU  | **250-300 MB** RAM, **60%** CPU  | Max **30000** users                     | Harder than most other frameworks                         | October 2026, still maintained  | None on the major we're using            |
| [TS/Hono](../../poc/backend/ts-hono/RESULT.md)       | Very simple                            | **90 - 100MB** RAM, **0%** CPU | **250-300 MB** RAM, **50%** CPU  | Max **30000** users                     | Okay, built into the library, still had to write the spec | November 2026, still maintained | June 2026, new releases after            |
| [TS/Nest](../../poc/backend/ts-nest/RESULT.md)       | Slightly hard, very complete framework | **~150MB** RAM, **0%** CPU     | **300-310 MB** RAM, **116%** CPU | Max **5000** users (see RESULT.md file) | Easy, built into the library                              | August 2026, still maintained   | November 2026                            |

## Final choice

We have decided to go with **Go with the Gin framework**.

This decision comes from the fact that Gin is a **very simple framework** to use, has a **wide ecosystem**, **simple OpenAPI** support.

Not only that, but Go has recently been gaining a lot of traction as a good, reliable language for Web Applications.
It is therefore interesting to learn as a skill.

Another interesting choice would've been **Nest** because it's very complete but it can be hard to master for newcomers to web backend programming.
