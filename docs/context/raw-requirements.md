# Raw Project Requirements

> Immutable archive of raw, unstructured project requirements captured during Phase 2 (`/agentic-context`).
> Append new timestamped sections below; never delete or overwrite prior entries.

<!-- Example:
## Raw Input — YYYY-MM-DD HH:MM UTC

Paste or write your raw project vision, problems, features, preferred stack, and constraints here...
-->


## Raw Input — 2026-12-21 10:35 UTC

> Source: `DRAFT.md`

# Project Goal

I want to build a web-based Project Request and Management System where clients can submit feature requests, bug reports, fixes, quick fixes, and other project-related concerns.

The system must support **multiple projects**, not just a single project. Since I manage multiple client projects, I want one centralized platform where all my clients can submit and track their requests.

## 1. Project Management and Client Access

- The system must support multiple projects.
- As a developer, I should be able to create projects and invite clients to join them.
- Each project should have a sharing or invitation feature.
- When I share a project (for example, "Inventory System"), the client should be able to accept the invitation or request access.
- Client access must require my approval before they can join.
- A project can have multiple clients and multiple developers.
- Each project must have its own members, requests, notifications, and group chat.

Once approved, clients can access their respective projects and start submitting requests.

## 2. Client Request Management

Clients should be able to submit different types of requests, including:

- Bug Reports
- Feature Requests
- Quick Fixes
- Improvements
- General Concerns
- Other project-related requests

For example, if a client encounters an authentication issue in the Inventory System, they should be able to submit a request describing the problem.

**Important:** Do not include priority or urgency selection. Remove options such as Urgent, ASAP, High Priority, and similar classifications. The developer will independently evaluate and manage the requests.

Each request should contain enough information for the developer to understand the concern, including its title, description, request type, and other relevant details.

## 3. Request Tracking Board (Trello-Like Interface)

Implement a Trello-like Kanban board for managing project requests.

Both developers and clients should have access to the same board view. However, their permissions and available actions must differ.

- Developers can move requests between statuses using drag-and-drop.
- Clients can view the current status of their requests.
- Clients must not be able to change request statuses.
- Every status change must trigger a notification for the client.

Use simple, client-friendly status names that are easy to understand without overwhelming non-technical users.

Suggested statuses:

1. **Submitted** – The request has been successfully submitted.
2. **Under Review** – The developer is reviewing the request.
3. **In Progress** – The developer is currently working on it.
4. **Ready for Testing** – The implementation is complete and ready for verification.
5. **Completed** – The request has been completed.
6. **Declined** – The request will not be implemented, with an explanation provided.

You may refine these statuses if you identify a better workflow.

## 4. Notifications System

Implement both real-time in-app notifications and email notifications.

### Developer Notifications

As a developer, I should immediately receive notifications when:

- A client submits a new request.
- A new member requests access to a project.
- A client sends a new chat message.
- Other important project activities occur.

### Client Notifications

Clients should receive notifications when:

- Their request status changes.
- A developer sends a message or responds to their concern.
- Their project access request is approved or declined.
- Other relevant project activities occur.

### Notification Requirements

- Use **Nodemailer-equivalent functionality for Go** to handle email notifications.
- Email notifications must use free email delivery options. Do not introduce paid email services.
- Implement real-time in-app notifications without relying on basic polling.
- Ensure the notification system is optimized, lightweight, and reliable.
- Avoid unnecessary database queries and excessive resource consumption.

## 5. Project-Based Group Chat

Every project must have its own chat system.

The chat should work like a group conversation where all authorized project members can communicate.

For example:

- Project A has one developer and three clients.
- All four members should be able to participate in the same project group chat.
- If another developer is assigned to the project, that developer should also be able to participate.

Requirements:

- Real-time messaging.
- Group chat support.
- Multiple developers and multiple clients per project.
- Display the sender's name and Google profile avatar.
- Real-time message delivery without basic polling.
- Proper message history and timestamps.
- Only authorized project members can access their project's conversations.

The messaging system should be optimized for performance and should not consume unnecessary server resources.

## 6. Authentication and User Profiles

Use **Google OAuth exclusively** for authentication.

Requirements:

- No traditional email-and-password login.
- No registration form requiring manually entered email and password.
- Users must authenticate directly through their Google accounts.
- Reuse the user's existing Google profile information.
- Use the Google account's existing profile avatar.
- Do not allow users to upload or customize their profile pictures.

Ensure authentication is secure and that project access is properly protected.

## 7. Multi-Developer Support and RBAC

The system must support multiple developers, not just a single developer account.

For example, I may have another developer working alongside me. Both developers should be able to manage assigned projects and collaborate on requests.

Implement a basic Role-Based Access Control (RBAC) system.

Suggested roles:

- **Owner / Super Admin** – Has complete control over the platform, projects, members, permissions, and system-wide configurations.
- **Developer** – Can access assigned projects, manage requests, update statuses, and participate in project conversations.
- **Client** – Can access approved projects, submit requests, view request statuses, and participate in project conversations.

Keep the RBAC implementation simple and maintainable. Avoid unnecessary permission complexity.

Make sure users can only access projects and resources they are authorized to access.

# Technology Stack

Use the latest stable versions available at implementation time.

### Frontend

- **Svelte** – Use Svelte with Vite.
- **Tailwind CSS** – Use the latest stable version.
- **shadcn-svelte** – Use the latest compatible version for prebuilt UI components.

The frontend must be a Single Page Application (SPA). SEO is not a requirement.

### Backend

- **Go (Golang)** – Use the latest stable version.
- **REST API** – Use RESTful API architecture.
- Implement real-time functionality for messaging and notifications.

### Database

- **PostgreSQL** – Use the latest stable version supported by the hosting environment.
- Use Neon PostgreSQL for the database.

### Real-Time Communication

Implement an efficient real-time communication mechanism for:

- Group messaging.
- In-app notifications.
- Request status updates.
- Other live project activities.

Do not rely on simple polling as the primary real-time communication mechanism. Choose an appropriate solution, such as WebSockets or Server-Sent Events (SSE), depending on the requirements.

### Email Notifications

Find a reliable, free Go email library that provides functionality comparable to Nodemailer in Node.js.

Requirements:

- Must be compatible with Go.
- Must support sending transactional emails.
- Must be lightweight and actively maintained.
- Must not require a paid email delivery service.

You may use an SMTP-based solution with a suitable Go email library.

# Hosting and Deployment

I prefer free hosting options with long-term usability. Design the system around the following hosting services:

| Component | Hosting Provider |
|---|---|
| Frontend | Vercel |
| Backend (Go) | Render |
| Database | Neon PostgreSQL |

Important considerations:

- The frontend must be compatible with Vercel deployment.
- The Go backend must be compatible with Render deployment.
- The database must work with Neon PostgreSQL.
- Account for the limitations of free hosting plans.
- Design the architecture to minimize resource consumption.
- Consider connection limits, server sleep behavior, WebSocket support, database connection pooling, and deployment constraints.

Do not assume that free hosting plans provide unlimited resources or guaranteed lifetime availability. Keep the architecture adaptable if I eventually migrate to paid hosting.

# Design Requirements

I want the application to have a design language similar to shadcn/ui.

The overall design should be:

- Minimalist.
- Modern.
- Clean.
- Professional.
- Lightweight.
- Easy to navigate.
- Consistent across all pages.

### Theme Support

Implement three theme options:

1. **Light Mode** – Default theme.
2. **Dark Mode** – Alternative dark theme.
3. **System Default** – Automatically follows the user's operating system appearance preference.

Theme selection should be dynamic and persistent across sessions.

### Branding

Generate a professional logo that fits the purpose and identity of the application.

The logo should be modern, recognizable, minimal, and appropriate for a project request and management platform.

Avoid generic AI-generated branding. Create a distinctive visual identity that can be used for the application, favicon, and other branding materials.

# Architecture and Code Quality

The application must be scalable, maintainable, modular, readable, and lightweight.

Follow these engineering principles:

- KISS (Keep It Simple, Stupid).
- SOLID.
- DRY (Don't Repeat Yourself).
- Separation of Concerns.
- Reusable Components.
- Modular Architecture.

### Code Readability

I want the codebase to be understandable even to developers who are not yet highly experienced.

Avoid unnecessary abstractions, complicated patterns, and overengineering.

Prioritize straightforward, maintainable implementations.

### Documentation

Every function and method should have clear documentation explaining:

- Its primary purpose.
- What it does.
- Its expected inputs and outputs when relevant.
- Its important relationships or interactions with other functions and modules.

For the frontend, use JSDoc-style documentation where appropriate. For Go, use idiomatic Go documentation comments.

Use simple, understandable English. Documentation should explain the purpose of the code rather than simply repeat what the implementation does.

### Code Reusability

- Identify repetitive logic and extract it into reusable components or functions.
- Avoid unnecessary duplication.
- Keep modules focused on specific responsibilities.
- Do not create abstractions unless they provide actual value.

### Performance and Optimization

Performance must be considered from the beginning, not treated as an afterthought.

- Optimize database queries.
- Avoid unnecessary API requests.
- Minimize frontend bundle size.
- Optimize real-time connections.
- Implement proper caching where beneficial.
- Use efficient database indexing.
- Avoid unnecessary dependencies.
- Prioritize lightweight implementations.

The goal is to build a sustainable application that remains easy to maintain as the number of projects, clients, developers, and requests grows.

# Testing and Deployment Rules

Testing is mandatory before anything reaches production.

Do not ship untested features or implementations.

Implement a comprehensive automated testing strategy covering all critical parts of the application.

### Required Testing Areas

**1. Unit Testing**

Test individual functions, methods, components, and business logic.

**2. Integration Testing**

Test interactions between different modules, including:

- Frontend and backend API communication.
- Database operations.
- Authentication.
- Project membership and access control.
- Request management.
- Notification delivery.
- Real-time messaging.

**3. End-to-End Testing**

Test complete user workflows, including:

- Google OAuth login.
- Project creation and sharing.
- Client access requests and developer approval.
- Client request submission.
- Developer request management.
- Drag-and-drop status updates.
- Real-time notifications.
- Project group messaging.
- RBAC and permission enforcement.

**4. Security Testing**

Pay particular attention to:

- Authentication and authorization.
- Project-level data isolation.
- API access control.
- Unauthorized project access.
- Input validation.
- Protection against common web vulnerabilities.
- Session and token security.

### Testing Tools

Select modern, widely adopted testing libraries compatible with the chosen technology stack.

Suggested tools:

- **Vitest** – Frontend unit and component testing.
- **Testing Library** – Frontend component testing.
- **Go testing package** – Backend unit testing.
- **httptest** – Backend HTTP handler testing.
- **Playwright** – End-to-end testing.

You may introduce additional tools if they provide meaningful testing coverage.

### Automated Deployment Pipeline

Implement an automated CI/CD workflow.

Before deploying to production:

1. Run code quality checks.
2. Run formatting and linting.
3. Run unit tests.
4. Run integration tests.
5. Run end-to-end tests where applicable.
6. Run production builds.
7. Verify that all required checks pass.

Production deployment must only proceed when the required checks have successfully passed.

Prioritize application stability, reliability, and security over deployment speed.

# Final Development Direction

Build this application as a real-world, production-ready project management and client communication platform.

The primary objective is to provide a centralized system where I can manage multiple client projects, receive feature requests and bug reports, track development progress, collaborate with other developers, and communicate with clients in real time.

Keep the implementation practical and avoid overengineering. Prioritize a clean architecture, maintainable code, optimized performance, and an excellent user experience.

**Important:** Make technical decisions based on compatibility with the selected stack and hosting providers. Do not blindly follow proposed technologies if there is a better, simpler, and more reliable alternative that satisfies the requirements.


## Raw Input — 2026-12-21 11:09 UTC

> Source: Inline developer security requirements added during Phase 3 (`/agentic-grill`)

### Security Requirements – Enterprise-Grade Security

Security must be a top priority throughout the entire web system. Implement comprehensive, enterprise-grade security measures to protect the application, its users, projects, requests, and sensitive data.

The system must be designed to withstand common and advanced web-based attacks. Do not settle for basic security implementations or rely solely on frontend validation.

Implement all security standards, best practices, and protective mechanisms appropriate for this type of multi-project web application.

**Key security requirements:**

- **DDoS Protection:** Implement rate limiting, request throttling, traffic filtering, and infrastructure-level DDoS mitigation to protect the application against traffic floods and denial-of-service attacks.
- **Web Application Security:** Follow OWASP Top 10 guidelines and implement protections against SQL injection, XSS, CSRF, SSRF, IDOR/BOLA, command injection, and other common vulnerabilities.
- **Authentication Security:** Implement secure authentication, strong password policies, secure session management, account protection, and appropriate authentication mechanisms.
- **Authorization and Access Control:** Enforce strict role-based and project-level access control. Users must only access resources and perform actions explicitly permitted by their assigned roles and project permissions.
- **Data Protection:** Encrypt sensitive information in transit and at rest. Use secure password hashing, proper secret management, and safe data-handling practices.
- **API Security:** Secure all API endpoints against unauthorized access, abuse, automated attacks, malicious payloads, and excessive requests.
- **Bot and Automated Attack Protection:** Implement appropriate bot detection, CAPTCHA or equivalent challenges, request validation, and anti-automation measures.
- **Web Crawling and Scraping Protection:** Prevent unauthorized automated scraping, enumeration, and harvesting of private application data. Ensure that sensitive pages, endpoints, and resources cannot be accessed by search engine crawlers or unauthorized bots.
- **Input Validation and Sanitization:** Validate and sanitize all incoming data on the server side. Never trust client-side validation.
- **Security Headers:** Configure appropriate HTTP security headers, including Content Security Policy (CSP), HSTS, X-Content-Type-Options, Referrer-Policy, and other relevant protections.
- **File Upload Security:** If file uploads are supported, validate file types, sizes, MIME types, and file contents. Prevent malicious file uploads and unauthorized file access.
- **Audit Logging and Monitoring:** Record security-sensitive activities, authentication attempts, permission changes, suspicious requests, and potential attack patterns. Implement monitoring and alerting for unusual activity.
- **Database Security:** Apply least-privilege database access, secure connection configurations, parameterized queries, proper transaction handling, and protection against unauthorized data access.
- **Dependency and Supply Chain Security:** Regularly scan dependencies for known vulnerabilities, avoid compromised packages, and maintain secure dependency management practices.
- **Infrastructure Security:** Secure the hosting environment, deployment pipeline, environment variables, network access, and production configuration.
- **Backup and Recovery:** Implement secure, encrypted backups and a reliable recovery strategy to protect against data loss, ransomware, and infrastructure failures.

**Important implementation principles:**

1. Apply security by design from the beginning of development, not as an afterthought.
2. Follow OWASP recommendations and relevant industry security standards, including OWASP ASVS, where applicable.
3. Use defense-in-depth instead of relying on a single security mechanism.
4. Apply the principle of least privilege across all users, roles, services, and infrastructure components.
5. Separate development and production security configurations.
6. Never expose sensitive information, credentials, internal system details, or private project data.
7. Conduct security testing and vulnerability assessments before production deployment.
8. Ensure that security measures do not unnecessarily compromise application performance or usability.

**Final objective:** Build a highly secure, resilient, and production-ready web application that minimizes its attack surface and is resistant to unauthorized access, data breaches, DDoS attacks, automated abuse, malicious crawling, and other security threats.

Do not claim that the system is completely unhackable or bulletproof. Instead, implement measurable security controls, continuously assess vulnerabilities, and maintain a security-first development approach.
