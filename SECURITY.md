# Security

## Reporting a vulnerability

Please don't open a public issue. Use "Report a vulnerability" in this repository's [Security tab](https://github.com/arthurdm10/ayra-ide/security), which sends a private report.

Include the commit you built, your distribution, the steps to reproduce the problem, and a sample file if one is needed. This is a small project, so a reply can take a few days. You will be credited in the fix unless you prefer not to be.

## Supported versions

Only the latest commit on `main` gets fixes. There are no releases yet.

## What counts

Ayra builds and runs code with your permissions and does not sandbox it. These are expected:

- Run, Debug, Run Testcases, Debug Binary, `--headless` and `--grade` execute the program.
- Build flags in `.ayra.json` can run commands during any build in the IDE, including the one for Show Size Report, and with `--headless` and `--grade --dump`.
- Building, debugging or testing a project can read any file you can read, through an include with an absolute path or a symlink in the tests folder.
- Commands typed in the GDB console can do anything GDB can.
- A program you run may find the AI API key in the environment Ayra was started with, and the Claude Code and Codex providers may send more than the preview shows. [AI Explain](docs/ai-explain.md) describes both.

These are vulnerabilities:

- Code from a project or binary runs just because you opened it.
- Opening a crafted binary, theme or project crashes Ayra, or makes it hang or use up all memory.
- Ayra accepts an `entry_file`, `tests_dir` or `include_paths` entry in `.ayra.json` that is outside the project folder.
- Ayra shows or saves the AI API key, or sends it anywhere but the endpoint you set.
- Ayra itself passes an AI provider something its preview did not show.
- A project turns on Explain with AI by itself.
