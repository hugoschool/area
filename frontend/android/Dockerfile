# Builds the web app and syncs it into the native Android project
FROM ghcr.io/pnpm/pnpm:12.26.0@sha256:a786cedd8eb12b4952d107fc1fd803b1f5dbd09bbe6b3ff324bdbabcb582e842 AS web

WORKDIR /app
COPY package.json pnpm-lock.yaml ./
RUN pnpm install --frozen-lockfile
COPY . .

RUN pnpm build
RUN pnpm exec cap sync android

# Builds the debug APK
FROM eclipse-temurin:21-jdk-jammy@sha256:d8f38a1b0dd10ea48bfdd161614157d29ef6154ca86371446dcd54cadcda8faf AS android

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
FROM nginx:1.29-alpine@sha256:5616878291a2eed594aee8db4dade5878cf7edcb475e59193904b198d9b830de

COPY android/nginx.conf /etc/nginx/conf.d/default.conf
COPY --from=android /app/android/app/build/outputs/apk/debug/app-debug.apk /var/www/

EXPOSE 8080
