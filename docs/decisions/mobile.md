# Decisions - Mobile

This document talks about decisions we took concerning the stack for the mobile application.

To evaluate different frameworks & languages, we have created small [POCs](../../poc/mobile).

## POCs

As a reminder, this is what needed to be done in the POCs.
Taken from the [README.md](../../poc/mobile/README.md) of the `poc/mobile` folder.

> [!NOTE]
> This POC is exactly the same as the Frontend one.

    ## Application creation

    Initialize the project, (remove everything from the template if needed) and integrate TailwindCSS into it.

    Create a very simple TODO list app. Everything must stay client side.

    When the client arrives on the page, do a simple request to `https://httpbin.org/anything` and display the user's IP (contained in the `origin` field) in the footer of the page.
    Make sure the request is done client side (client component).

## Comparative table

> [!NOTE]
> You can redirect yourself to the "result documents" by clicking on the name of each.

| Name                                              | Ease of use | Making an API Call | Documentation | Ecosystem                                                                                                  | Release date                    | Security incidents |
| ------------------------------------------------- | ----------- | ------------------ | ------------- | ---------------------------------------------------------------------------------------------------------- | ------------------------------- | ------------------ |
| [Capacitor](../../poc/mobile/capacitor/RESULT.md) | Very simple | Very simple        | Okay          | Same as React, has a few libs                                                                              | December 2026, still maintained | None               |
| [Expo](../../poc/mobile/expo/RESULT.md)           | Simple      | Simple             | Good          | All the libs from React Native, quite decent ecosystem, better than Capacitor if we're talking mobile only | November 2026, still maintained | None               |

## Final choice

We have decided to go with **Capacitor**.

This decision comes from the fact that it is a very compatible mobile framework with lots of different JavaScript / Web frameworks.

It directly creates a webview application from our current frontend codebase, making the transition very simple.

However, there are a few tradeoffs compared to Expo:
- the application runs inside a webview, not in native components: the feel is slightly less "native", and heavy screens can be slower than React Native's;
- the mobile-specific ecosystem is smaller: Expo ships many device features out of the box (push notifications, camera, biometrics), while Capacitor relies on plugins, some of them community-maintained;
- Expo's tooling (EAS) covers builds and over-the-air updates in one place; with Capacitor, builds go through Xcode / Android Studio or third-party services.

These tradeoffs are acceptable for us because our web client already exists: reusing it as the mobile client keeps one UI codebase to maintain, which matters for a small team.
If we ever need deep native features (heavy background processing, widgets), Expo would be the stronger choice.
