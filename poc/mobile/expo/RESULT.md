# POC - expo

## Usage

Run the `expo` POC by doing `pnpm install`, then `pnpm start` (`expo start`).

You can then press `w` to open it in your browser, `i` / `a` to open it in an iOS simulator / Android emulator, or scan the QR code with the [Expo Go](https://expo.dev/go) app on a physical device.

## Ease of use

### Library itself

The library is simple to use. The setup was done with `create-expo-app` (blank TypeScript template), which scaffolds a runnable project with a single `App.tsx` root component, the same file layout as the React example.

React Native has no server components by default, so the whole app is a "client component".

To use a "state", you have to use `useState`. The state is never changed directly: a new array is given each time (`[...todos, todoInput]`, `todos.filter(...)`).

To store data from an input, you need to give its `value` and update it in `onChangeText` (the React Native equivalent of `onChange`). `onKeyUp` becomes `onSubmitEditing` to submit on Enter.

### API call

Making an API call was simple using the `fetch` API inside a `useEffect`, which only runs client side. There are no CORS issues, unlike web-only frameworks.

There is no built-in data fetching helper, real projects usually add a library such as TanStack Query.

## Documentation

The official documentation (https://docs.expo.dev) is very clear, with fundamentals, guides for every SDK module and an official interactive tutorial.

Expo is the de-facto standard way to build React Native apps, so most React Native resources (tutorials, courses, answers) assume Expo.

## Ecosystem

Very wide ecosystem. Expo ships its own set of maintained packages (`expo-router`, `expo-image`, `expo-splash-screen`, `expo-secure-store`, etc.) covering most native needs without writing native code, and the whole React Native ecosystem is available on top (state management, storage, animations with Reanimated, testing with Jest/Maestro). The Expo EAS services (build, submit, OTA updates) close the loop from code to store deployment.

## Library release date

The version of Expo we're using (SDK 58, `expo ~58.0.26`) is the current major SDK line. It is actively maintained by Expo (the company) and the community, with a new SDK roughly 2-3 times a year and frequent patch releases.

## Major security incidents

No significant publicly-disclosed security vulnerability in the Expo framework itself in recent years.

Incidents that do get reported in this space are typically in third-party npm packages (supply-chain attacks on popular JS libraries), rather than Expo or React Native core.
