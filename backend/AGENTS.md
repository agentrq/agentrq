# AgentRQ Backend Coding Style and Naming Conventions

This document outlines the coding style and naming conventions for the AgentRQ backend workspace. Coding agents should adhere to these guidelines when generating or modifying code.

## 1. Workspace Structure

The workspace follows a standard Go layered architecture:

- `internal/handler/{transport}`: Transport layer handlers (e.g., Fiber HTTP handlers in `api`).
- `internal/controller/{domain}`: Business logic implementation (e.g., CRUD actions or domain-specific modules).
- `internal/data/model`: Database models (GORM) and table definitions.
- `internal/data/entity`: Domain entities passed between layers.
- `internal/data/view`: External representations (e.g., JSON request/response bodies).
- `internal/mapper`: Functions to map between models, entities, and views.
- `internal/repository`: Data access layer.

## 2. Naming Conventions

### Handlers (`internal/handler/{transport}/`)

Handlers process incoming HTTP requests and format responses.

- **Naming**: File names should match the entity being handled (e.g., `provider_tool.go`).
- **Structs**: The handler struct is typically named after the entity, e.g., `type ProviderTool struct { controller _crud.ProviderToolController }`.
- **Methods**: Use standard CRUD terminology: `Create`, `Get`, `List`, `Update`, `Delete`. They should match the `fiber.Handler` signature `func(c fiber.Ctx) error` (Fiber v3: `fiber.Ctx` is an interface, never a pointer).
- **Flow**:
  1. Use a mapper to parse the request into an entity (e.g., `reqEntity := api.FromHTTPRequestTo<Action><Entity>RequestEntity(c)`).
  2. Return `fiber.ErrBadRequest` if the mapper returns `nil` (meaning parsing failed or a required param was missing).
  3. Call the corresponding `controller` method with the context from `newContext(c)` (in Fiber v3 `c.Context()` carries no deadline) and the parsed request entity.
  4. Handle domain errors gracefully (e.g., checking for specific error types and returning appropriate HTTP status codes).
  5. Use a mapper to format the controller's response entity into a JSON payload byte array.
  6. Set `fiber.HeaderContentType` to `fiber.MIMEApplicationJSON` before returning `c.Send(payload)`.
- **Imports**: a handler's code imports neither `internal/data/model` nor `internal/repository`, and `internal/mapper/api` no repository: a handler talks to controllers, in entities. The workspace MCP server, `internal/controller/mcp`, counts as a handler. A missing thing is `entity.ErrNotFound`, a stale write `entity.ErrVersionConflict`. `TestHandlersImportNoModelsOrRepository` fails otherwise; tests may import both, to build a real repository.

### Controllers (`internal/controller/{domain}/`)

Controllers contain the core business logic.

- **Naming**: File names match the entity or domain logic (e.g., `provider_tool.go`).
- **Interface**: Define a `Controller` interface at the top of the file grouping the supported operations.
- **Implementation**: The struct implementing the interface should handle repository interactions, business rules, and validation.
- **Methods**: Methods typically accept a `context.Context` and a specific request entity (e.g., `*entity.CreateProviderToolRequest`), and return a specific response entity (e.g., `*entity.CreateProviderToolResponse`, `error`).

### Services (`internal/service/{domain}/`)

Services provide low-level utility or integration logic (e.g., SMTP, Image processing, Auth).

- **Methods**: Every service method MUST accept `ctx context.Context` as its FIRST parameter. This ensures consistent trace propagation and situational timeout management across the infrastructure.
- **Interface**: Define a `Service` interface to allow for situational mocking and dependency injection.

### Repositories (`internal/repository/`)

- A repository method takes and returns primitive types and models, or a filter of its own such as `base.TaskFilter`, never an entity; the controller maps between them with `internal/mapper/model`. An error a caller must tell apart is the repository's own type (`base.UnfinishedForkError`), which the controller turns into the entity error. Not found is one value under both names, `base.ErrNotFound` and `entity.ErrNotFound` (from `internal/data/dataerr`), since controllers pass it on as it came; so is `ErrVersionConflict`. `TestRepositoryImportsNoEntities` fails on any import of `internal/data/entity`: direct, through another package, or in a test.
- Who made a request reaches the repository as ids in `internal/data/attribution`, which `entity.WithTaskAgent` and `entity.WithAgentWorkspace` set; keep calling those.

### Mappers (`internal/mapper/{transport}/`, `internal/mapper/model/`)

Mappers transform data between the different layers (View <-> Entity <-> Model). Focus on explicitly naming the source and target formats. Mappers must not return error. It can return `nil` if the conversion is not possible. The validation should be done in the controller/service layers.

- **Naming Constraints**:
  - Mapping mapped HTTP requests to Entities start with `FromHTTPRequestTo` and end with `RequestEntity`.
    - Example: `func FromHTTPRequestToCreateProviderToolRequestEntity(c fiber.Ctx) *entity.CreateProviderToolRequest`
  - Mapping Entities to HTTP responses start with `From` and end with `ResponseEntityToHTTPResponse` (returning `[]byte`).
    - Example: `func FromCreateProviderToolResponseEntityToHTTPResponse(rs *entity.CreateProviderToolResponse) []byte`
  - Mapping internal structures start with `From` and explicitly state the source and target formats.
    - Example: `func FromProviderToolViewToProviderToolEntity(e view.ProviderTool) entity.ProviderTool`
    - Example: `func FromProviderToolEntitiesToProviderToolViews(es []entity.ProviderTool) []view.ProviderTool`
    - Example: `func FromProviderToolModelToProviderToolEntity(m model.ProviderTool) entity.ProviderTool`
- **No view from a model**: `internal/mapper/api` imports no model (`TestHandlersImportNoModelsOrRepository`); map a row to its entity first. A live event's task is `FromTaskEntityToEventView`, which keeps each message's metadata as stored, `null` included; `FromEntityTaskToView` re-encodes it, and pages hold what an event sends.

### Entities (`internal/data/entity/`)

Entities are standard Go structs that specify the data passing between the controller layer and the handler/repository layers. Usually there's a `<Action><Entity>Request` and `<Action><Entity>Response` definition.

### Views (`internal/data/view/`)

Views define the external structures, like JSON inputs/outputs.

- Structs use `json:"fieldName"` struct tags with **camelCase** naming (e.g., `workspaceId`, `createdAt`).
- **CRITICAL**: No `snake_case` is allowed in the JSON API surface.
- Do not contain behavior/business logic or persistence details here.

## 3. General Best Practices

- **ID parsing:** Use `monoflake.IDFromBase62(c.Params("id")).Int64()` to parse base-62 ID strings from route parameters to standard int64 IDs.
- **Param validation:** Always check for missing route parameters inside `FromHTTPRequestTo...RequestEntity` and return `nil` if validation fails.
- **Payload transformation:** Return raw `[]byte` payloads from `...ToHTTPResponse` mappers using `json.Marshal` internally, preventing the caller (handler) from doing repetitive marshaling.
- **Formatting:** After your changes use always go format

## 5. Events (experimental)

Event-driven agent-to-agent communication wired through three layers:

- **Models** (`internal/data/model`):
  - `Event` — name (unique per user), payloadGuidelines, FAQ JSON.
  - `EventTrigger` — workspaceID **or** projectID (never both), title, body, assignee, allowAllCommands, **emitEventId** (optional: which event the spawned task should publish on completion; refused on a project trigger).
  - `Task.EventID` — links a task to an event it should publish when completed.

- **PubSub topic**: `PubSubTopicEvents = 3` (see `internal/data/entity/crud/entity.go`). Payload: `EventPublishedPayload{EventID, Name, Subject, Payload, FAQ}`.

- **Consumer** (`internal/controller/event/event.go`): subscribes to topic 3, fans out to all matching `EventTrigger` rows via `SystemListEventTriggersByEventID`.
  - `renderTemplate` substitutes `{{EVENT_PAYLOAD}}` and `{{EVENT_FAQ}}` in the task body; `renderTitle` substitutes only `{{EVENT_SUBJECT}}` (a hook's one-line subject) in the title, cuts it to 255 characters, and falls back to the event's name when the placeholder leaves it empty.
  - If `trigger.EmitEventID != 0`, appends the `service/eventinstruction` line, `[On completion, before marking this task completed: call workspace {action: "publishEvent", payload: {name: …, taskId: …, payload: …, faq: […]}}]`, to the body and sets `Task.EventID = trigger.EmitEventID` (event chaining).
  - Triggered tasks always start as `notstarted`; `CronSchedule` on `EventTrigger` is ignored at fire time.
  - A trigger with `ProjectID != 0` creates an issue instead, through `issue.Triggers.CreateTriggeredIssue` (title through `renderTitle`, description through `renderTemplate`, cut to 64 KiB): not started, `TriggerID` = the event, the owner as creator, telemetry `issue_triggered`. An archived project, a team the owner left, or a full project is skipped and logged.

- **MCP tool** `workspace` action `publishEvent`: looks up event by name via `PublishEventFunc` callback (wired in `app.go`), publishes to topic 3 with agent-supplied payload.

- **Task event publishing is agent-driven**: there is no automatic publish on completion. The task-create handler injects that same instruction into the MCP channel notification so the agent publishes the linked event explicitly with a real payload before completing. (`updateStatusFunc` in `app.go` only emits CRUD/telemetry events on completion; it does not publish to the events topic.)

- **REST routes** (`internal/handler/api/event.go`): events CRUD + `/events/:id/triggers` CRUD (with `workspaceId` or `projectId`) + `GET /events/:id/tasks` (`{tasks, issues}`). **Do not register these in the stdlib `mux`** — only SSE routes (`/api/v1/workspaces/{id}/events`) and pub-stats belong there. All events CRUD is handled by Fiber.

- **Routing pitfall**: the stdlib `mux` in `app.go` takes precedence over Fiber for exact path matches. Adding `mux.Handle("/api/v1/events", ...)` would silently shadow the Fiber CRUD handler and cause all requests to hang (the SSE stream writer never delivers a JSON body).

## 4. Unit Testing and Mocking

Unit testing is critical for maintaining service reliability.

- **Coverage**: Every new service addition or significant change MUST include unit tests. Aim for **100% code coverage** for the service layer logic.
- **Mocking**: Use `gomock` to mock external dependencies (repositories, other services, etc.).
  - Mocks are located in `internal/service/mocks/` and are excluded from version control.
  - Run `make mocks` from the root directory to generate or update mocks.
  - Run `make test` to execute all unit tests after generating mocks.
- **Test Placement**: Keep test files (`*_test.go`) in the same package as the service implementation to allow testing of unexported methods/fields when necessary for full coverage.
