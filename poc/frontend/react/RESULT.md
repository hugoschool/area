# POC - react

## Usage

Run the `react` POC by doing `pnpm install`, `pnpm run build` then `pnpm run preview`.

You can then go to `http://localhost:4173/` on your browser.

## Ease of use

### Library itself

The library is simple to use. The setup was done with Vite, TailwindCSS is added with the `@tailwindcss/vite` plugin.

To use a "state", you have to use `useState`. The state is never changed directly: a new array is given each time (`[...todos, todoInput]`, `todos.filter(...)`).

Classes are named using `className` property.

To store data from an input, you need to give its `value` and update it in `onChange`.

### API call

Making an API call was simple using the `fetch` API inside a `useEffect`, which only runs client side.

There is no built-in data fetching helper, real projects usually add a library such as TanStack Query.

## Documentation

The official documentation (https://react.dev) is very clear, with interactive examples.

React is the most used frontend library, so there are a lot of tutorials, courses and answers about it.

## Ecosystem

By far the widest ecosystem (routing, forms, data fetching, UI kits such as shadcn/ui or MUI, meta-frameworks such as Next.js).

## Library release date

The version of React we're using (19.3.1) was released on 14th October 2026. It is actively maintained by Meta and the community.

## Major security incidents

The last "Critical" security incident was "React2Shell" ([CVE-2025-55182](https://react.dev/blog/2025/12/03/critical-security-vulnerability-in-react-server-components), CVSS 10/10), reported on December 3rd 2025.

It only concerns React Server Components, which this POC does not use.
