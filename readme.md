# lightpc

A lightweight, thin-layer skeleton for quickly bootstrapping cross-platform applications. It helps you build a cross-platform desktop app rapidly through conventions, based on wails + web technology.

- Lightweight: Contains only the necessary thin-layer startup interfaces, with no complex design.
- Convention over configuration: Conventions guide development and design.
- Programmability: Friendly to secondary development and highly programmable.
- Decoupling: Strongly decoupled design.

# Usage

Clone the repo, build once, then run the binary:

```sh
git clone --depth=1 git@github.com:wensboy/lightpc.git <project_dir>
cd <project_dir>/src
task build
./src/bin/lightpc --mode 2
```

`--mode` is required and selects how the application starts:

| Mode | State |
| --- | --- |
| `0` | TUI, not implemented yet |
| `1` | Web server, not implemented yet |
| `2` | Desktop window |

An unimplemented mode exits with `bootstrap: mode is unrealized`. `lightpc --help` lists the flags the current build accepts.

Everything the application keeps lives under one directory, so removing it resets the app:

| Path | Contents |
| --- | --- |
| `~/.config/lightpc/` | User configuration directory |

# Development

Toolchain versions are pinned; `task` refuses to run with a different pnpm.

| Tool | Version |
| --- | --- |
| Go | 1.26.0 |
| Node | 24.20.0 |
| pnpm | 12.16.1 |
| [Task](https://taskfile.dev) | latest |

Install the toolchain, then let the first task pull the rest:

```sh
corepack enable && corepack prepare pnpm@12.16.1 --activate
task install:frontend:deps
```

| Task | Does |
| --- | --- |
| `task dev` | Runs with hot reload for both sides |
| `task build` | Builds a production binary into `src/bin/` |
| `task build:dev` | Same, with the development frontend bundle |
| `task package` | Wraps a production build into an installer |
| `task run` | Runs the built binary |

Run the tests directly; there is no task for them:

```sh
cd src && go test ./...
cd src/frontend && pnpm build
```

Two details that catch newcomers:

- **Bindings are generated, not committed.** `frontend/bindings/` is written by `task generate:bindings` on every build. After changing what the backend exposes, run that task before `pnpm build` in the frontend, or the frontend will not compile.
- **Configuration is documented by schema.** `data/conf/*.json` ships with a matching schema under `data/conf/schema/`; a new field belongs in both, and the file is validated at start up.

Where to go next:

- [Project structure](./docs/ref/project-structure.md)
- [Backend rules](./docs/ref/backend-rules.md)
- [Frontend rules](./docs/ref/frontend-rules.md)
- [Feature notes](./docs/feature/)

# Contributing

Currently, customization through a fork is the only recommended approach; contributions are not accepted.

# License

[MIT](./LICENSE)
