# Security

kcook compiles and runs C code it did not write by hand: model-generated (or scripted) patches to SQLite, built with SQLite's own `configure` and `make`, then exercised with SQL. Treat a kcook run like running an untrusted build script.

## What kcook does to contain it

- **Edits never touch your checkout.** Every candidate is applied in a private git worktree of a snapshot under `.kcook/`. The analyzed tree is only read.
- **Builds and SQL runs go through one runner.** With [bubblewrap](https://github.com/containers/bubblewrap) (`bwrap`) installed, each command runs with `--unshare-all` (no network, separate PID/IPC/user namespaces), system directories mounted read-only, a private `/tmp`, and only the session's worktree and a scratch directory writable.
- **Resource limits on every command:** CPU time, address space, file size, process count, no core dumps (Linux rlimits), plus a wall-clock timeout.
- **No bwrap, weaker sandbox.** Without bubblewrap kcook still runs, with rlimits and timeouts only, and prints a warning. Generated code can then read your files and reach the network. `kcook doctor` tells you which mode you are in.
- **No model call unless you ask for one.** The default provider, `fake`, sends nothing. A live run needs `--provider`, `--model` and the provider's key in the environment. The $0 providers (`gemini`, `openrouter`, `cloudflare`, `local`) are capped by `--max-calls`, and `openrouter` accepts only `:free` models. `anthropic` is paid and refuses to start without an explicit `--budget-usd`, which is checked before every call. `--replay` never touches the network.

If you run kcook against models you don't control, I recommend doing it inside a VM or a disposable container as well, with bwrap available.

## Reporting a vulnerability

Please report it privately through GitHub's private vulnerability reporting (the repository's **Security** tab, then **Report a vulnerability**), not in a public issue. Include the kcook version (`kcook version`), your OS, and the sandbox mode `kcook doctor` reports.

Sandbox escapes, ways generated code can write outside its worktree, and ways to make kcook send data or spend money without the flags above are all in scope. I'll acknowledge a report within a week. kcook is a one-person project at 0.x, so fixes land on the latest release only.
