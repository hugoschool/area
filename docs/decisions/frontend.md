# Decisions - Frontend

This document talks about decisions we took concerning the stack for the frontend.

To evaluate different frameworks & languages, we have created small [POCs](../../poc/frontend).

## POCs

As a reminder, this is what needed to be done in the POCs.
Taken from the [README.md](../../poc/frontend/README.md) of the `poc/frontend` folder.

    ## Application creation

    Initialize the project, (remove everything from the template if needed) and integrate TailwindCSS into it.

    Create a very simple TODO list app. Everything must stay client side.

    When the client arrives on the page, do a simple request to `https://httpbin.org/anything` and display the user's IP (contained in the `origin` field) in the footer of the page.
    Make sure the request is done client side (client component).

## Comparative table

> [!NOTE]
> You can redirect yourself to the "result documents" by clicking on the name of each.

| Name                                            | Ease of use              | Setting up Tailwind                    | Making an API Call | Documentation | Ecosystem          | Release date                    | Security incidents                  |
| ----------------------------------------------- | ------------------------ | -------------------------------------- | ------------------ | ------------- | ------------------ | ------------------------------- | ----------------------------------- |
| [React](../../poc/frontend/react/RESULT.md)     | Very simple, great setup | Very simple, directly in the setup     | Very simple        | Very complete | The **widest**     | October 2026, still maintained  | React2Shell, CVSS 10, December 2025 |
| [Svelte](../../poc/frontend/svelte/RESULT.md)   | Very simple, great setup | Very simple, directly in the setup     | Simple             | Good          | Gaining popularity | October 2026, still maintained  | CVSS 8.4, January 2026              |
| [VueJS](../../poc/frontend/vuejs/RESULT.md)     | Very simple, great setup | Very simple, one command to install it | Very simple        | Very good     | Wide ecosystem     | November 2026, still maintained | None yet in 2026                    |
| [Angular](../../poc/frontend/angular/RESULT.md) | Very simple, great setup | Very simple, directly in the setup     | Complicated        | Okay          | Big ecosystem      | November 2026, still maintained | CVSS 6, October 2026                |

## Final choice

We have decided to go with **React with the React Router framework**.

This decision comes from mostly React's ecosystem being very varied and easy to get into.
It's also a good choice for our mobile application, lots of frameworks exists to create an easy web application using React (React Native, Expo etc...)

Other frameworks also are quite varied but there isn't as much documentation / libraries as there is by using React.

We're also going to use the **Tailwind CSS** library for the page styling for its simplicity and integration in lots of other libraries.
