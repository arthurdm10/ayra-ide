# Explain with AI

Explain with AI asks a language model to explain a few lines of your assembly in plain language. It is **off by default**. Nothing is sent until you read the exact text in a preview and press **Send**.

The answer can be wrong and still sound sure. Check it against the Registers panel and the instruction hover.

## Turn it on

1. Open Settings (`Ctrl+,`), choose the **Appearance** tab and scroll down to **AI EXPLAIN (OPTIONAL)**.
2. Click **AI Explain** so that it shows ON.
3. Choose a **Provider**: **HTTP endpoint**, **Claude Code** or **Codex**.
4. For **HTTP endpoint**, fill in **Endpoint (OpenAI-compatible)** and **Model**, then press **Apply** or `Enter`.

The same settings are the `ai` block of `config.json`. [Configuration](configuration.md#ai) lists every key.

```json
"ai": {
  "enabled": true,
  "provider": "http",
  "base_url": "http://localhost:11434/v1",
  "model": "llama3.2"
}
```

## Choose a provider

### A model on your own machine: Ollama

1. Install [Ollama](https://ollama.com) and get a model, for example `ollama pull llama3.2`.
2. Make sure the Ollama server is running (`ollama serve` starts it).
3. Run `ollama list` and copy the model name.
4. In Settings, keep the endpoint `http://localhost:11434/v1` and paste the name into **Model**.

### A model on your own machine: LM Studio

1. Install [LM Studio](https://lmstudio.ai), then download and load a model.
2. Start its local server.
3. In Settings, set the endpoint to `http://localhost:1234/v1` and **Model** to the model name LM Studio shows.

Some local servers can pass a request on to a cloud model. Ayra IDE only looks at the address, so check which model you picked.

### A hosted endpoint

Any server that answers the OpenAI chat format (`POST <endpoint>/chat/completions`) works. Set the endpoint to the part before `/chat/completions`, usually ending in `/v1`, and set **Model** to a name the service offers. The service may charge you.

If it needs an API key, put the key in the `AYRA_AI_API_KEY` environment variable before you start the IDE. This keeps the key out of your shell history:

```bash
read -rs AYRA_AI_API_KEY && export AYRA_AI_API_KEY
./ayra-ide
```

The key is sent only to the endpoint. The IDE does not write it to `config.json` or show it, and removes it from its environment at startup, so the programs it starts do not inherit it. A program running under your own user account can probably still find it in the IDE's `/proc/<pid>/environ`, so do not run code you distrust while a key is set.

Endpoint rules:

- It must start with `http://` or `https://`, with no user name, password, `?query` or `#fragment`. Settings puts the default back if you type something else.
- Redirects are refused, so your text cannot be passed on to an address you did not see.
- A plain `http` endpoint ignores `HTTP_PROXY`. An `https` endpoint uses your proxy settings.
- Use `https` for anything that is not on your own machine. Plain `http` sends your text and key unencrypted.

### Claude Code or Codex

1. Install the `claude` or `codex` command, following its maker's instructions.
2. Sign in once in a terminal: run `claude` and use `/login`, or run `codex login`.
3. In Settings, choose **Claude Code** or **Codex**.

`./ayra-ide --doctor` shows whether the commands are installed. Both are optional.

Each command uses the account it is signed in to, counts against that account's quota and uses its own default model. Your text goes to that company's servers.

These are agents that can use tools, not plain chat models. Ayra IDE starts them in an empty temporary folder with their tools limited:

| Provider | What it can still do besides reading your preview |
| --- | --- |
| Claude Code | Its tools are turned off. It may add its own instructions to what you send. |
| Codex | It runs in a read-only sandbox. It may add its own instructions, and it **can read other files on this machine**, so their contents could leave it. |

In a test on 2026-12-28 (Claude Code 2.1.358, codex-cli 0.180.0), Claude Code could neither read nor create files. Codex could read a file outside its folder but could not create one. A newer version of either command may behave differently.

Agy is not offered: in the same test (agy 1.6.4) it read and created files without asking.

## Explain some lines

1. Select the lines. With no selection, the line with the cursor is used. The limit is 100 lines and 8 KiB.
2. To include register values, pause your program in the debugger first.
3. Press `Ctrl+Shift+P`, type `Explain` and choose **Explain with AI…**. It has no shortcut of its own; you can [give it one](shortcuts.md#changing-a-shortcut).
4. Read the preview. It shows where the text goes and, for an endpoint, the model. Below are the full prompt under **Prompt:** and the fixed instructions under **Instructions (the same every time):**. The arrow keys, `PgUp` and `PgDn` scroll it.
5. Press **Send**, or **Cancel** (`Escape`).

To change the font of the preview and the answer, open Settings, go to **Fonts** and choose **AI Explain**.

The preview opens every time. Its first line tells you where the text goes:

- **Sends the text below to … on this machine**: the endpoint is `localhost` or a loopback address such as `127.0.0.1`. **Send** has the focus, so `Enter` sends.
- **⚠ Sends the text below to …. It leaves this machine.**: every other address, and always Claude Code and Codex. **Cancel** has the focus, so move to **Send** with `Tab` or click it.

For an endpoint, the same line also says **Your API key is sent with it.** when a key is set, and **The connection is not encrypted.** when the address is plain `http` and not on this machine. The key itself is never shown. For Claude Code and Codex it says what the command may do besides reading your text.

While it waits, **Cancel** stops the request and closes the dialog. Closing the IDE, or ending it with `Ctrl+C` in its terminal, also stops it. An endpoint's answer appears as it arrives; Claude Code and Codex return it all at once, as does an endpoint that does not stream. An endpoint that refuses a streamed answer with status 400, 422 or 501 is asked once more for the whole answer, so it gets your text twice. **Copy** copies the finished answer, **Close** dismisses it. After an error, **Retry** sends the same text again; it has the focus only for an endpoint on this machine, otherwise **Close** has it. After **Send**, the first line reads **Sent to …**, even if the connection failed. A request is given up after 120 seconds (`ai.timeout_sec`), however much has arrived. The Console notes each send, with its size and destination.

While an answer is arriving, a warning above it says **Incomplete**. The view follows the new text until you scroll up, and follows again when you scroll back to the end. A leading `<think>` block, the reasoning some models write first, is never shown.

If the request times out or breaks off, the text received so far stays on screen, marked **Incomplete answer**, below the error. The same happens when the service cuts the answer off at its length limit or with a content filter. **Retry** sends the same text again and starts a new answer.

## What is sent

- The fixed instructions shown in the preview.
- The whole lines you selected, with their comments.
- The assembler (GAS or NASM), the syntax (Intel or AT&T), the tab's file name and the line numbers.
- The IDE's own short summary of each instruction in those lines (up to 24), with its operand forms, flags and required CPU features.
- Only while the program is paused: the general-purpose registers, the flags, the top 8 stack slots (with symbol names), the instruction about to run, the stop reason or signal, the disassembly syntax and, if the program stopped in the tab in front, that file and line. These values come from your program and may include its data.

An endpoint also gets the model name, and the API key if you set one.

## What is never sent

- Other lines of the file, or other files, except the instruction about to run while paused.
- Console output and the program's input.
- Memory dumps.
- Build errors and warnings.

This is what Ayra IDE puts in the request. Codex can read files by itself, as the table above says.

## Check the answer

The answer is shown as plain text. It is never run and never written into your file. An incomplete answer is not checked for invented instructions.

Ayra IDE looks for invented instructions. If a word used as an instruction is not in its instruction table, you see **⚠ Not in the instruction table** with the words (at most 8). The check is simple:

- It reads only text inside backticks or fenced code blocks.
- It checks the instruction word, not its operands. A real instruction used wrongly is not reported.
- It can report a word that is not an instruction, such as `stdout`.

No warning does not mean the answer is right.

## Lock it off (for instructors)

- Start the IDE with `AYRA_AI=off`. Any value other than `on`, `1`, `true`, `yes` or empty locks it, so a typo also locks.
- Or put `"disable_ai": true` in the project's `.ayra.json`. It applies to that open folder. After an edit, run **Refresh Workspace**. A `.ayra.json` with invalid JSON or a value of the wrong type also locks Explain. So does a misspelled key such as `disableAI` or `disable-ai`, unless its value is `false`. The Console warns about every key it does not know. A typo that changes the letters, such as `disabel_ai`, only gets that warning, so check that Settings shows **LOCKED**.

While locked, Settings shows **LOCKED** and names what turned it off. A project file can only turn AI off: it cannot turn it on or choose where text goes.

The lock stops this feature of the IDE. It does not stop a learner who changes the variable or the file, and it cannot stop a browser or another program.

## If it does not work

| Message | What to do |
| --- | --- |
| `AI Explain is off. Turn it on in Settings.` | Turn it on. |
| `AI Explain is turned off by …` | It is locked. The message names the lock. |
| `AI Explain has no model. Set one in Settings.` | Fill in **Model**. |
| `Nothing to explain.` | Put the cursor on a line with text, or select some. |
| `Select at most 100 lines to explain.` | Select fewer or shorter lines. |
| `No answer from … after 120 s.` | A local model may still be loading. Try again, or raise `ai.timeout_sec`. |
| `… did not finish the answer in 120 s.` | The model is slow or the answer long. Raise `ai.timeout_sec`, or select fewer lines. |
| `…: the reply ended early` or `…: read the reply` | The connection closed before the answer was done. **Retry**. |
| `…: the answer reached the length limit and was cut off` | The service stopped the model at its token limit. Select fewer lines, or raise the limit on the server. |
| `…: a content filter cut the answer off` | The service withheld the rest. Try another model or endpoint. |
| `… is not installed` | Install the command and check that it is on your `PATH`. |
