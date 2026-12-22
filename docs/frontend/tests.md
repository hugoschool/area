# Frontend tests

This document explains how the frontend test suite is organized, how to run it,
and how to add new tests.

The frontend uses [Vitest](https://vitest.dev) as the test runner,
[Testing Library](https://testing-library.com/docs/react-testing-library/intro/)
for React components, [user-event](https://testing-library.com/docs/user-event/intro)
for browser-like interactions and [MSW](https://mswjs.io) to mock API requests.

All tests run against a mocked backend. No database or Go backend is required.

## Running the tests

See the frontend section of [`BUILDING.md`](../BUILDING.md) for the standard
test, watch and coverage commands.

Additional commands from the `frontend/` directory:

```sh
# Run a single file
pnpm vitest run app/lib/workflow.test.ts

# Run tests whose name matches a string
pnpm vitest run -t "validateDraft"

# Check TypeScript types (includes React Router type generation)
pnpm typecheck

# Check formatting and lint rules
pnpm biome ci
```

CI runs `pnpm test:coverage` in the frontend test job and writes the coverage
summary to the GitHub Actions job summary. The local report is written to
`frontend/coverage/`; open `frontend/coverage/index.html` to inspect uncovered
lines.

## Configuration

The Vitest configuration lives in [`frontend/vitest.config.ts`](../../frontend/vitest.config.ts):

- `environment: "jsdom"` renders components in a simulated browser DOM.
- `globals: true` exposes `describe`, `it`, `expect` and `vi` globally.
- `setupFiles` loads `app/test/setup.ts` before each test file.
- `include` collects `app/**/*.{test,spec}.{ts,tsx}`.
- `clearMocks`, `restoreMocks`, `unstubEnvs` and `unstubGlobals` reset test
  state automatically.
- `resolve.alias` maps `~` to `app/`, so tests use the same imports as the
  application (`~/lib/workflow`, `~/components/Login`, ...).
- Coverage includes `app/**/*.{ts,tsx}` and excludes tests, `app/test/**` and
  `app/routes.ts`.

## Shared test utilities

The shared test infrastructure lives in `frontend/app/test/`:

| File | Purpose |
| --- | --- |
| `setup.ts` | Global setup: starts/closes the MSW server, resets handlers and `localStorage` after each test, loads i18n, registers jest-dom matchers and stubs browser APIs that jsdom does not implement (`matchMedia`, `ResizeObserver`, `scrollIntoView`). |
| `server.ts` | Exports the MSW `setupServer()` instance used by tests. Tests register handlers with `server.use(...)`. |
| `i18n.ts` | Initializes i18next synchronously with the real English and French translation files from `public/locales/`. |
| `fixtures.ts` | Reusable catalog fixtures (`testCatalog`, `testIndex`) and capabilities used across workflow tests. |

Each test file gets a clean `localStorage` and a fresh MSW handler stack, so
tests should set the state they need (`localStorage.setItem("token", ...)`,
`server.use(...)`) inside the test or `beforeEach`.

## Writing a new test

1. Create a file named `*.test.ts` or `*.test.tsx` next to the source file.
2. Use `describe`/`it` and test names that describe the expected behavior.
3. Set up required state explicitly:
   - set `localStorage` (`token`, `api-url`) when the code expects a session;
   - add MSW handlers with `server.use(http.get(...))`;
   - use `testCatalog`/`testIndex` from `~/test/fixtures` for workflow data.
4. Prefer user-visible queries and real interactions:
   - `screen.getByRole`, `getByLabelText`, `getByText`;
   - `userEvent.setup()` and `await user.click(...)`;
   - `await screen.findBy...` / `waitFor` for async results.
5. Wrap components that use router hooks in `MemoryRouter` (and define the
   destination routes when testing navigation).
6. Mock browser or library APIs only when jsdom cannot provide them. Common
   global stubs already exist in `app/test/setup.ts`.
7. Run the specific file while developing, then run the full checks:

   ```sh
   pnpm vitest run app/path/to/file.test.tsx
   pnpm test
   pnpm typecheck
   pnpm biome ci
   ```

## Common pitfalls

- **Missing MSW handler**: if a component fetches an endpoint, add a handler
  with `server.use(...)` in that test. Handlers are reset after every test.
- **Navigation does nothing**: components using `useNavigate` need a
  `MemoryRouter` and a matching route for the destination to observe the
  change.
- **Queries find two elements**: multiple inputs can share a label in the build
  screen (for example `Name` in the header and inspector); use `getAllBy*` and
  pick the intended element.
- **Async state not updated**: use `findBy*`/`waitFor`; direct `getBy*` runs
  before effects and promise callbacks settle.
- **I18n text mismatch**: tests use the real English translations, so assert
  the user-facing English string rather than a translation key.
- **Module-level cache**: modules such as `lib/api/catalog.ts` keep state between
  imports. Use `vi.resetModules()` and dynamic imports when testing cache
  behavior, or mock the module for route tests.
- **jsdom limitations**: React Flow, clipboard, location assignment and layout
  measurement may need targeted mocks; see `WorkflowCanvas.test.tsx` and
  `Profile.test.tsx` for examples.
