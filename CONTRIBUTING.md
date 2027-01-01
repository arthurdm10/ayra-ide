# Contributing to Ayra IDE

Bug reports, lesson corrections and pull requests are welcome. For a larger change, open an issue first so we can agree on the approach before you spend time on it.

## Reporting a problem

For a bug, include your distribution, the output of `./ayra-ide --doctor`, and the smallest source file that shows it. For a mistake in a lesson, name the lesson and the step, and link a source if you have one.

Report security problems privately, as [SECURITY.md](SECURITY.md) describes.

## Setting up

[README.md](README.md#build-it) lists the packages you need. `make ci` also needs `nasm`, `clang`, the 32-bit GCC libraries (`gcc-multilib` on Ubuntu) and [golangci-lint](https://golangci-lint.run) 2.x, because a skipped test counts as a failure. A few tests depend on how recent assemblers behave and fail on Ubuntu 24.04. The pull request check runs on Ubuntu 26.04.

```bash
make build
make test-fast    # every test once, in parallel
make ci           # what the pull request check runs
```

If you change `internal/debug` or `internal/headless`, run `make gdb-matrix` too. It uses podman (`make gdb-matrix CONTAINER=docker` for docker) and runs the debugger tests on GDB 12 to 18, which do not all behave the same. A pull request that changes either package gets that run as a check of its own.

Pull requests also get a security check: `make vuln` looks for known vulnerabilities in the dependencies, and CodeQL looks for security bugs in the code.

## Where things are

```text
cmd/ayra-ide/          entry point and wiring
internal/
  config/              settings and themes
  workspace/           folders, tabs, sessions, .ayra.json
  lang/                tokenizer, completion, hover, rename, formatting, lint
  toolchain/           GAS, NASM and Clang builds, disassembly, ELF reading
  debug/               the GDB/MI and rr debugger
  pty/                 terminals for the program console
  filedialog/          system file dialogs
  app/                 state, commands and background work
  tutorial/            lessons and their checks
  headless/            the command-line modes
  ai/                  Explain with AI
  elfsafe/             safe reading of untrusted ELF files
  ui/                  everything drawn with Gio
```

Only `internal/ui` and `cmd/ayra-ide` may import Gio. The rest has to work and be tested without a display. [AGENTS.md](AGENTS.md) has the full set of rules. It is written for coding agents, but the rules apply to everyone.

## Pull requests

- Add a test for what you change. Tests use testify.
- Add user-visible changes to `CHANGELOG.md` under `[Unreleased]`, and update the page in `docs/` that covers them.
- You may use AI tools. Read and test what they produce before you send it, since you are the one answering for it in review.

Contributions are accepted under the project's licenses: GPL-3.0-or-later for the IDE, its documentation and the lesson text, and [0BSD](LICENSE-EXAMPLES) for templates and lesson code.
