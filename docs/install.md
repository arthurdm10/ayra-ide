# Installing Ayra IDE

These steps are written so that an AI agent can follow them for a user, but they work just as well by hand. They build Ayra from source and install it for one user in `~/.local`.

**Rules for agents**

- Run the steps in order, and stop at the first check that fails. Tell the user what failed instead of working around it.
- Show the user every `sudo` command before you run it. If `sudo -n true` fails, `sudo` needs a password: ask the user to run the command in their own terminal, then continue.
- Use `sudo` only for the system packages in step 2, never for `make install`.
- Ask before you install anything optional, upgrade the system, or edit a shell startup file.
- Do not use `go install`. It cannot build Ayra, because `go.mod` replaces the editor component with a fork.

Each command block runs on its own, so it does not matter if your shell forgets variables or the current directory between blocks.

## 1. Check the machine

```bash
uname -sm
cat /etc/os-release
```

The first line must be `Linux x86_64`. Ayra does not run on anything else, so stop there if it is different.

`ID` in the second output chooses the packages in step 2. If it is not listed there, use `ID_LIKE`. If neither matches, tell the user that their distribution is untested and ask how to continue.

## 2. Install the system packages

These are the C compiler and headers for the build, and the assemblers and debugger that Ayra runs.

### Ubuntu and Debian

Needs Ubuntu 24.04 or Debian 13, or newer.

```bash
sudo apt-get update && sudo apt-get install -y \
  git curl ca-certificates gcc libc6-dev binutils gdb nasm make pkg-config \
  libwayland-dev libx11-dev libx11-xcb-dev libxcursor-dev libxfixes-dev \
  libxkbcommon-dev libxkbcommon-x11-dev libegl-dev libgles-dev
```

### Fedora

```bash
sudo dnf install -y \
  git curl ca-certificates gcc binutils gdb nasm make pkgconf-pkg-config \
  wayland-devel libX11-devel libXcursor-devel libXfixes-devel \
  libxkbcommon-devel libxkbcommon-x11-devel libglvnd-devel
```

### Arch Linux

```bash
sudo pacman -S --needed --noconfirm \
  git curl ca-certificates gcc binutils gdb nasm make pkgconf \
  wayland libx11 libxcursor libxfixes \
  libxkbcommon libxkbcommon-x11 libglvnd
```

If pacman cannot download a package (error 404), its package list is out of date. Ask the user to update the system with `sudo pacman -Syu` first. Do not run `pacman -Sy` with package names: Arch does not support partial upgrades.

## 3. Get the source

```bash
git clone https://github.com/arthurdm10/ayra-ide.git ~/ayra-ide
```

If `~/ayra-ide` already exists, do not overwrite it. When it is a clone of this repository, use it as it is; otherwise ask the user for another place, and use that path in the steps below. Keep the folder after the install, because updating and uninstalling use it.

## 4. Check Go

```bash
go version
```

With Go 1.21 or newer, go to step 5. The build downloads the exact version that `go.mod` asks for, and leaves the installed one alone.

If Go is missing or older, download it into a cache folder that only this build uses:

```bash
set -e
version=$(awk '$1 == "go" { print $2 }' ~/ayra-ide/go.mod)
archive="go$version.linux-amd64.tar.gz"
mkdir -p ~/.cache/ayra-ide-build
cd ~/.cache/ayra-ide-build
curl -fsSLO "https://dl.google.com/go/$archive"
echo "$(curl -fsSL "https://dl.google.com/go/$archive.sha256")  $archive" | sha256sum -c -
rm -rf go
tar -xzf "$archive"
rm "$archive"
```

## 5. Build and install

```bash
cd ~/ayra-ide && PATH="$HOME/.cache/ayra-ide-build/go/bin:$PATH" GOTOOLCHAIN=auto make install
```

The first build downloads the dependencies and can take several minutes, so allow a long timeout. It installs the program as `~/.local/bin/ayra-ide`, with an icon and a menu entry.

`PATH` puts the Go from step 4 first if you downloaded it. `GOTOOLCHAIN=auto` is needed because some distributions, such as Fedora, turn off the download of newer Go versions.

## 6. Check the installation

```bash
~/.local/bin/ayra-ide --doctor
```

This must exit with `0`. Read the lines too:

- `MISSING` or `BROKEN`: a required tool is not usable. Go back to step 2.
- `warn`: GDB is older than 12, so debugging may not work. Tell the user.
- `opt`: an optional tool is not installed. This is fine.

Then build and debug a small program, which needs no window:

```bash
set -e
dir=$(mktemp -d)
printf '.globl _start\n_start:\n  mov $60, %%eax\n  xor %%edi, %%edi\n  syscall\n' > "$dir/check.s"
~/.local/bin/ayra-ide --headless --until-exit "$dir/check.s"
rm -r "$dir"
```

This must also exit with `0`. It prints a snapshot of the program as JSON.

## 7. Finish

```bash
case ":$PATH:" in *":$HOME/.local/bin:"*) echo "on PATH" ;; *) echo "not on PATH" ;; esac
```

The `ayra-ide` command and the menu entry both need `~/.local/bin` on `PATH`. If it is not there, offer to add it to the user's shell startup file. Some distributions add the folder at login once it exists, so logging out and in again may be enough.

Tell the user:

- how to start it: **Ayra IDE** in the application menu, or `ayra-ide <folder or file>`
- that Ayra does not sandbox the programs it builds and runs, so code they don't trust belongs in a virtual machine
- which optional tools they could add: `clang` (a third assembler), `rr` (record and replay), `qemu-system-x86_64` (boot sectors and kernels; see [the packages](bare-metal.md#requirements)), `fontconfig` (lists their fonts), and an `xdg-desktop-portal` backend, `zenity` or `kdialog` for file dialogs if their desktop has none

## Updating

```bash
git -C ~/ayra-ide pull --ff-only
```

Then repeat steps 4 to 6.

## Uninstalling

```bash
make -C ~/ayra-ide uninstall
```

This keeps the settings in `~/.config/ayra-ide`. Ask the user before you delete those or the `~/ayra-ide` folder. `~/.cache/ayra-ide-build` can always be deleted.
