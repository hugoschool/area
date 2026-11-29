# POC - vuejs

## Usage

Run the `vuejs` POC by doing `pnpm install`, `pnpm run build` then `pnpm run preview`.

You can then go to `http://localhost:4173/` on your browser.

## Ease of use

### Library itself

The library is simple to use. The setup was done with Vite, TailwindCSS is added with the `@tailwindcss/vite` plugin.

The TODO list is a single file component (`src/App.vue`) using `<script setup>`.

To use a "state", you just have to use a `ref`. Arrays can be changed directly (`todos.value.push(...)`). The only trap is remembering `.value` in the script part (it is not needed in the template).

Classes are named using `class` property.

To store data from an input, you just need to "bind" it (`v-model`).

### API call

Making an API call was pretty simple using the `fetch` API inside `onMounted`, which only runs client side.

## Documentation

The official documentation (https://vuejs.org/guide) is one of the clearest, with an interactive tutorial and playground.

## Ecosystem

Wide ecosystem with official libraries for the common needs (Vue Router, Pinia), Nuxt as the meta-framework, and many UI kits (Vuetify, PrimeVue). Smaller than React's, but bigger than Svelte's.

## Library release date

The version of Vue we're using (3.5.46) was released on 20th November 2026. It is actively maintained.

## Major security incidents

No advisory was found for the `vue` package itself in 2026. The recent ones concern libraries around it, for example an XSS in Vue I18n ([CVE-2026-118257](https://advisories.gitlab.com/npm/@intlify/core/CVE-2026-118257/)) in October 2026.
