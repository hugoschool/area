# Additional features

This document summarizes the additional features selected for the project.

These additional features are documented, and will be tracked, in their own GitHub issues.

Most of the content comes from the subject itself.

## [Container orchestration (SYS-K8S)](https://github.com/hugoschool/area/issues/44)

**From the subject**:
- The Kubernetes manifests for the whole product are versioned in a dedicated directory, covering deployments, services, entry point, configuration and secrets.
- The product runs on a local or managed cluster during the defense, and the evaluator reaches the web client through its entry point.
- The server runs with multiple replicas and keeps answering when the evaluator deletes one.
- Configuration and secrets come from cluster objects, not from images or container files. This requirement carries its own minimal probes and secret wiring, and never requires SYS-HEALTH or SYS-SECRETS.
- The group diagnoses a deliberately broken component with the cluster command line.

**Learning rationale**: deploying and orchestrating a real application, beyond the simple deployments of previous projects.

## [Release automation (SYS-RELEASE)](https://github.com/hugoschool/area/issues/45)

**From the subject**:
- Every integration into the main branch builds the server and web client images once, tags them with the commit they come from, and publishes them to a registry, and the evaluator pulls one by its tag.
- Pushing a version tag produces a release by automation, referencing its published images, carrying the installable Android application, and listing a changelog generated from the history since the previous release.
- The deployment runs the published images and never builds on its target, and the evaluator matches the version reported by the running product to a release and its commit.
- A deployment whose post-deployment check fails is stopped and the previous release is put back without human action, shown in the automation history or provoked live with a deliberately broken release. This check never requires SYS-HEALTH.
- A single documented command or action redeploys any earlier release, and the evaluator does it.
- A live status badge in the README.md shows the state of the main branch and leads to its latest run.

**Learning rationale**: creating real releases of real applications.

## [Administration area (ENG-ADMIN)](https://github.com/hugoschool/area/issues/46)

**From the subject**:
- An administrator role protects an administration area, and a normal user is refused.
- Administrators can inspect and disable users and services: a disabled user can no longer authenticate, and AREA depending on a disabled service stop triggering.
- Administrators can inspect user AREA without learning third party tokens.
- State changing administrative actions are audited with actor and time.
- The administration area links to execution records rather than duplicating them when SYS-OBS is also selected.

**Learning rationale**: building a good and complete administration page, not just a web application.

## [Shareable templates (ENG-TEMPLATES)](https://github.com/hugoschool/area/issues/47)

**From the subject**:
- A user exports an AREA from the web client as a single portable file containing no credentials or tokens.
- Another user imports it and binds it to their own service subscriptions.
- A missing service subscription is reported by name, and nothing is created.
- A tampered or structurally invalid definition is rejected at import, and nothing is created.
- The format is documented and versioned, including the policy for older versions.

**Learning rationale**: reproducible, secure and portable workflow sharing.

## [Backup and restore (SYS-BACKUP)](https://github.com/hugoschool/area/issues/43)

**From the subject**:
- Timestamped database backups run on a schedule and are stored outside the database container.
- A single documented command or script restores a backup.
- The evaluator destroys data and sees a successful restore, with the product working on the previous data.
- The worst case data loss is stated and follows from the schedule.
- Third party tokens in backups are encrypted, or the documentation states what protects them.

**Learning rationale**: knowing how to backup and restore from a database — and doing it right.

## [Encryption at rest (SEC-CRYPTO)](https://github.com/hugoschool/area/issues/48)

**From the subject**:
- The group shows what a database dump exposed before encryption and identifies the sensitive data.
- Third party tokens are encrypted at rest with an authenticated cipher, and the evaluator reads ciphertext in the database.
- The key lives outside the source, the repository and the database, and its provisioning is documented.
- No token, in clear or encrypted, appears in the logs of a full AREA run.
- Key rotation is documented, including what happens to data encrypted with the previous key.
- A tampered token is detected and refused when the evaluator alters one byte

**Learning rationale**: handling data responsibly, keeping it encrypted against attacks.
