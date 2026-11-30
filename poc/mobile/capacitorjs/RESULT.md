# POC - capacitorjs

## Usage

Run the `capacitorjs` POC by doing `pnpm install`, then:

- as a classic web app: `pnpm run dev`, or `pnpm run build && pnpm run preview`
- as a native app: `pnpm run build` then `npx cap sync`, and `npx cap open android` / `npx cap open ios` (requires Android Studio / Xcode), or `npx cap run android` with a connected device/emulator

The web app itself is identical to the [react frontend POC](../../frontend/react/) (Vite + React + Tailwind), wrapped with Capacitor for native.

## Ease of use

### Library itself

Capacitor is a native runtime wrapper around a web app, so the app code is unchanged: same `useState` patterns, same `className` Tailwind classes.

Setup was done by installing `@capacitor/core`, `@capacitor/cli` (plus `@capacitor/android` / `@capacitor/ios` for the native projects), then `npx cap init` (one command, creates `capacitor.config.ts`) and `npx cap add android` / `npx cap add ios` (generates the native projects). The web build output (`dist/`) is copied into the native projects with `npx cap sync`.

### API call

Works exactly like the React POC.

## Documentation

The official documentation (https://capacitorjs.com/docs) is clear and well organized (getting started, workflow, guides, per-plugin API references).

The community documentation is smaller than React's, but the workflow is well covered (live reload, icons/splash screen, CI publishing).

## Ecosystem

Wide ecosystem. Capacitor ships official first-party plugins for native APIs (`@capacitor/camera`, `geolocation`, `push-notifications`, `haptics`, etc.), and the community maintains a large plugin registry (capacitorjs.com/plugins).

Since the app is a regular web app, the whole npm ecosystem works as-is, and native features not covered by a plugin can be implemented directly in Swift/Kotlin with custom native code.

## Library release date

The version of Capacitor we're using (9.0.0) was released on 30th November 2026.
It is actively maintained by Ionic, with a new major version roughly once a year and frequent patch releases.

## Major security incidents

No significant publicly-disclosed security vulnerability in Capacitor itself in recent years.
