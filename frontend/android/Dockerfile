# Builds the web app and syncs it into the native Android project
FROM ghcr.io/pnpm/pnpm:12.31.0@sha256:e995993dd0438c025b50b4aa23206755956c391793a3ee3ad84afe34e843a881 AS web

WORKDIR /app
COPY package.json pnpm-lock.yaml ./
RUN pnpm install --frozen-lockfile
COPY . .

RUN pnpm build
RUN pnpm exec cap sync android

# Builds the debug APK
FROM eclipse-temurin:21-jdk-jammy@sha256:22f88be5b263ffcbe2e2d70eeea13478a6010736146194f0bfb7f68d91d5bbf1 AS android

ENV ANDROID_HOME=/opt/android-sdk
ENV PATH=${ANDROID_HOME}/cmdline-tools/latest/bin:${ANDROID_HOME}/platform-tools:${PATH}

RUN apt-get update \
    && apt-get install -y --no-install-recommends curl unzip \
    && rm -rf /var/lib/apt/lists/*

# Install the Android SDK (CLI + tools)
RUN curl -fsSL https://dl.google.com/android/repository/commandlinetools-linux-11076708_latest.zip -o /tmp/cmdline-tools.zip \
    && mkdir -p ${ANDROID_HOME}/cmdline-tools \
    && unzip -q /tmp/cmdline-tools.zip -d ${ANDROID_HOME}/cmdline-tools \
    && mv ${ANDROID_HOME}/cmdline-tools/cmdline-tools ${ANDROID_HOME}/cmdline-tools/latest \
    && rm /tmp/cmdline-tools.zip

RUN yes | sdkmanager --licenses > /dev/null \
    && sdkmanager "platform-tools" "platforms;android-37.0" "build-tools;36.0.0"

# Capacitor gradle files reference node_modules
# The synced project (web assets + generated plugins) lives inside android/
COPY --from=web /app/node_modules /app/node_modules
COPY --from=web /app/android /app/android

WORKDIR /app/android
RUN --mount=type=cache,target=/root/.gradle ./gradlew --no-daemon assembleDebug

# Serves the APK so it can be downloaded straight from a device
FROM nginx:1.31-alpine@sha256:25a0ee122bb000ec1286aa01f6dd34c8e01fb1a2c730e723398c513093cdc2c8

COPY android/nginx.conf /etc/nginx/conf.d/default.conf
COPY --from=android /app/android/app/build/outputs/apk/debug/app-debug.apk /var/www/

EXPOSE 8080
