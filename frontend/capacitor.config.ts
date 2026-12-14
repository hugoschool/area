import type { CapacitorConfig } from "@capacitor/cli";

const config: CapacitorConfig = {
    appId: "com.hugoschool.area",
    appName: "area-frontend",
    webDir: "build/client",
    server: {
        // Development only: allow plain-HTTP backends (e.g. http://<host-ip>:8080).
        // Android blocks cleartext HTTP by default since API 28.
        cleartext: true,
    },
    android: {
        // Development only: the WebView serves the app over https://localhost,
        // so requests to a plain-HTTP backend are mixed content.
        allowMixedContent: true,
    },
};

export default config;
