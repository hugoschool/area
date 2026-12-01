# Architecture

This document details the backend architecture chosen for our AREA project.

> Status: Accepted (2026-11-30)
>
> Revisions of this decision are recorded in the PRs/commits that changed it, with their evidence and cost.

## Project explanation

The application server must:

- serve two clients (web and mobile) through a single public API;
- run workflows autonomously: hooks detect Actions and trigger REActions without user interaction;
- support local and OIDC authentication, and delegated OAuth 2.0 access to third-party services;
- be developed, deployed and operated by a small team within an 8-week project.

The architecture must let hooks run unattended while keeping business logic isolated behind abstractions, without spending the whole timeline on operational complexity.

## Choices

We thought about a couple of different architectural choices for our AREA project:
- Modular monolith
- Modular monolith + worker
- Microservices
- Serverless

### Modular monolith

The modular monolith architecture allows us to have a single application which does most of the work.

The application is organized in different modules (auth, users, actions, reactions, etc.) which only expose what they want other modules to see (a module won't expose its internals).

This architecture is not only simple to implement, but also simple to maintain and easy to test.

Concerning performance, it is one problem of the monolith. If the monolith is under a great load, we must scale the entire application.

### Modular monolith + worker

This is pretty much the same as the modular monolith with one particularity: the monolith doesn't directly "execute" the tasks.

Instead, it saves the tasks into a database queue (usually Redis is used for this), where then a worker takes the job and executes it.

The reason behind this choice would be to complete the **ENG-ASYNC** requirement.

### Microservices

Microservices would split our architecture into lots of different services:
one service for auth, another for tasks, another for user (setting, preference), etc...

This is a very interesting choice as it allows us to have a completely modular app, all of the services would be talking between them using gRPC.

However, the microservices approach comes with a couple of downsides:
It is complicated to implement correctly, it is complicated to test, requires a lot of effort to get running.

It has also been shown in the recent years that the microservices approach is not the ideal one usually, and can bring down performance and bring up costs.

### Serverless

The serverless architecture would split our application into many small functions, deployed on a cloud provider (ex: AWS Lambda, Cloudflare Workers).

Each function would handle a single responsibility: one for auth, one for actions, one for reactions, etc. The functions would be triggered on demand, and we would only pay for the actual execution time.

This is an interesting choice as it scales automatically with no operational effort, and the cost at low usage is essentially zero.

However, it comes with significant downsides: the application becomes highly coupled to the chosen cloud provider (vendor lock-in), cold starts can add latency to every request, and local development and testing become complicated. Functions are also stateless by design, so any state (sessions, queues) must live in external services, which adds even more coupling.

## Final choice

We have validated with the POCs that single-process backends are sufficient for this project:
- All evaluated stacks run a JWT-authenticated API with OpenAPI documentation as a single process.
- During load testing using k6, we've seen that some frameworks can handle a lot of users (during POCs, we saw that Go using Gin can handle 20k users without problems and up to 40k users).

We finally decided to go with a **Modular monolith** architecture.

We were interested by Microservices as it is interesting to learn technically speaking, however it might be too long to implement for an 8 week project.

The modular monolith architecture gives us:
- the simplicity of a single application to develop, deploy and operate (unlike Microservices & Serverless)
- testing in a single space
- doesn't require much orchestration between services (unlike Microservices)
- only one place to audit & harden (local authentication, OIDC, and the storage of delegated OAuth 2.0 credentials), unlike Microservices which multiply secret-holding services and require service-to-service authentication

Later on, we could perhaps add a worker to fulfill the `ENG-ASYNC` requirement however it isn't in our plans currently.

The tradeoffs are that we must scale the entire application, and one module that fails might impact the entire application.
