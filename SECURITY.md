# Security

## Reporting a vulnerability

Please don't open a public issue. Use "Report a vulnerability" in this repository's [Security tab](https://github.com/arthurdm10/ayra-ide/security), which sends a private report.

Include the commit you built, your distribution, the steps to reproduce the problem, and a sample file if one is needed. This is a small project, so a reply can take a few days. You will be credited in the fix unless you prefer not to be.

## Supported versions

Only the latest commit on `main` gets fixes. There are no releases yet.

## What counts

Ayra builds and runs code with your permissions and does not sandbox it. These are expected:

- Run, Debug, Run Testcases, `--headless` and `--grade` execute the program.
- Build flags in `.ayra.json` can run commands during any build in the IDE, including the one for Show Size Report.
- Commands typed in the GDB console can do anything GDB can.

These are vulnerabilities:

- Code from a project or binary runs just because you opened it.
- A crafted binary, theme or project file crashes Ayra, or makes it hang or use up all memory.
- `entry_file`, `tests_dir` or `include_paths` in `.ayra.json` reach a file outside the project folder.
- The AI API key leaks, or Explain with AI sends something its preview did not show.
- A project turns on Explain with AI by itself.
