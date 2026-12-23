<p align="center">
  <img src="docs/banner.png" alt="Coolify Mirror: move Coolify apps between servers with one command" width="100%">
</p>

<p align="center">
  <a href="https://github.com/mtalavi/coolify-mirror/releases/latest"><img alt="release" src="https://img.shields.io/github/v/release/mtalavi/coolify-mirror?style=flat-square&color=8b5cf6"></a>
  <a href="https://github.com/mtalavi/coolify-mirror/actions/workflows/ci.yml"><img alt="ci" src="https://img.shields.io/github/actions/workflow/status/mtalavi/coolify-mirror/ci.yml?style=flat-square&label=tests"></a>
  <img alt="go" src="https://img.shields.io/badge/Go-1.26-00ADD8?style=flat-square&logo=go&logoColor=white">
  <img alt="coolify" src="https://img.shields.io/badge/Coolify-v4.3%20%7C%20v4.4%20%7C%20v4.5%20%7C%20v4.6%20%7C%20v4.7-6366f1?style=flat-square">
  <img alt="platform" src="https://img.shields.io/badge/linux-amd64%20%7C%20arm64-22c55e?style=flat-square">
  <a href="LICENSE"><img alt="license" src="https://img.shields.io/badge/license-MIT-a1a1aa?style=flat-square"></a>
  <a href="https://hub.xerj.org/contributors/mtalavi"><img alt="XERJ Corpus Hub contributor" src="https://hub.xerj.org/contributors/mtalavi/badge.svg"></a>
</p>

<p align="center">
  <b>Backup, live backup and migration for Coolify: back up one domain, a few, or a whole Coolify server — then restore it on another Coolify by pasting one command.</b><br>
  Projects, environments, env vars, secrets, volumes, files, images and proxy settings arrive intact and start through Coolify itself.<br>
  <b>New:</b> data backups without the app images, incremental backups every 15 minutes and a live backup within seconds of every change — <a href="#-data-backup-incremental-and-live-backup">data, incremental and live backup</a>.<br>
  <b>New in 1.10:</b> automatic off-site backups — every night to Google Drive, S3, SFTP or a folder; lost the server? <a href="#-automatic-off-site-backups--lost-the-server-back-in-minutes">back in minutes</a>.
</p>

<p align="center">
  <a href="https://coolify-mirror.pages.dev"><picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/demo-dark.gif">
    <img src="docs/demo-light.gif" width="100%" alt="Animated demo of a real move: on the old server one command installs coolify-mirror, a project is backed up and shared; on the new server the pasted command downloads, verifies and restores it, and the shop site answers from the new server">
  </picture></a>
</p>

<p align="center">
  <a href="https://coolify-mirror.pages.dev"><b>Website</b></a> ·
  <a href="#-quick-start--move-apps-in-4-steps"><b>Quick start</b></a> ·
  <a href="#-automatic-off-site-backups--lost-the-server-back-in-minutes"><b>Off-site backups</b></a> ·
  <a href="#-data-backup-incremental-and-live-backup"><b>Data &amp; live backup</b></a> ·
  <a href="#-install">Install</a> ·
  <a href="#-walkthrough--every-screen">Walkthrough</a> ·
  <a href="#-how-it-works">How it works</a> ·
  <a href="#-command-line">CLI</a> ·
  <a href="#-safety">Safety</a> ·
  <a href="#-limitations">Limitations</a> ·
  <a href="#-changelog">Changelog</a>
</p>

---

## ⚡ Quick start — move apps in 4 steps

> [!NOTE]
> **You need:** two servers with **Coolify v4.3, v4.4, v4.5, v4.6 or v4.7, both on the same version** (the tool checks it and says which one to upgrade) · SSH as `root` or a `sudo` user on both · the new server must reach the old one on **port 443** (Coolify's proxy port — already open). On big servers, run inside `tmux` so a dropped SSH connection can't stop a long copy.

### ① Old server — make the backup

SSH into the **old** server and run:

```bash
curl -fsSL https://raw.githubusercontent.com/mtalavi/coolify-mirror/main/install.sh | sudo sh
```

The menu opens. Answer the screens like this:

| Screen | What to do |
|---|---|
| *What do you want to do?* | **Back up apps** → `enter` &nbsp;(everything at once: *Back up the whole server*) |
| *Which project should be backed up?* | `↑` `↓` to the project → `enter` — everything in it comes along &nbsp;·&nbsp; several: `space` on each, then `enter` |
| *Ready to back up* | check the list → **Start the backup** |
| *How should the other server get this backup?* | **Share a link through Coolify's proxy on port 443** |

Two commands for the new server appear. Press **`c`** to copy the first one (it installs coolify-mirror and restores) straight to your own computer's clipboard — even over SSH, in Windows Terminal, iTerm2, WezTerm and most modern terminals; otherwise select it with the mouse. If coolify-mirror is already installed there, press **`s`** for the short one: `sudo coolify-mirror restore CODE`. Both end with the **share code** (`203.0.113.10/hi4i-2dzx-…`). Keep this window open while the new server downloads (it shows the progress), or press `b` to keep sharing in the background for 24 h.

<img src="docs/shots/07-share.png" width="760" alt="the command for the new server">

### ② New server — restore

SSH into the **new** server and **paste the command you copied** (right-click or `Ctrl+Shift+V`). It looks like this:

```bash
curl -fsSL https://raw.githubusercontent.com/mtalavi/coolify-mirror/main/install.sh | sudo sh -s restore 203.0.113.10/hi4i-2dzx-hmeg-42qp-palx-52s7-zq
```

It installs the tool, downloads the backup and verifies it. **Nothing changes on this server until you answer Yes:**

| Screen | What to do |
|---|---|
| *Restore these resources into this Coolify?* | read the list → **Yes** |
| *Domains* | `enter` on each line keeps the domain — or type the new one |
| *Everything is running. Also rebuild the N app(s) from Git now?* (only for apps Coolify builds) | **No** (recommended): done, everything keeps running as it is · **Yes**: downloads the code from Git and builds it here once, to prove later deploys work (slow) |
| *Address of this Coolify panel* (whole-server restore only) | keep **this server's address** (recommended) — the old server's address only once its DNS points here |

Wait for the green **Restore complete · everything verified**, then open the new Coolify: the project is there, running.

<img src="docs/shots/13-complete.png" width="760" alt="restore complete">

### ③ Switch over

- Point each domain's DNS **A record** to the new server's IP.
- On the old server, stop the moved apps and turn off their scheduled tasks and backups.

### ④ Free the disk space — on both servers

```bash
sudo coolify-mirror
```

**Saved files & disk space** → **All backups** → first line **ALL** → `enter` → **Yes**. On the new server, once everything works, also delete the safety copies (*Everything kept here*). Without the menu: `sudo coolify-mirror files delete --backups`.

<details>
<summary><b>Keys</b> · <b>if something goes wrong</b></summary>

| Key | Does |
|---|---|
| `↑` `↓` | move |
| `enter` | choose / continue |
| `space` | tick several lines |
| `/` | search a list |
| `esc` | back (in the main menu: quit) |
| `ctrl+c` | stop |

| You see | Do this |
|---|---|
| the Coolify versions differ | upgrade the older Coolify to the same version, then run the same command again |
| the new server can't connect | port 443 of the old server is blocked. On the old server press `q`, then *Share a saved backup* → the same backup → *Share a link on port 8123* (the tool offers to open it in `ufw`), allow 8123 in your provider's firewall too, and run the **new** command it shows |
| SSH dropped during the download | keep the old server sharing and run the same command again — the download continues where it stopped |
| the new server has no GitHub access | use the second command the old server shows (*No GitHub access there?*) |
| *Restored, but NOT operational* | the reason is printed right above it; full log in `/data/coolify-mirror/logs/` |
</details>

## 🛟 Automatic off-site backups — lost the server? Back in minutes

A backup that lives on the server it protects is gone with that server. Coolify Mirror can make a **whole-server backup every night**, send it **anywhere [rclone](https://rclone.org) reaches** (Google Drive, S3 and S3-compatible storage, SFTP, Dropbox, OneDrive, Backblaze B2… 70+) or to a folder, **check the copy, then delete it from the server** so it never fills the disk. If the server burns, a new one is running again in minutes — with **one key you keep yourself**.

**① Once: the recovery key** — it opens every backup on any server; it is shown once and never stored on the server. Send it to yourself by email and/or Telegram (Coolify's own mail settings and Telegram bot are used), and keep it in a password manager:

```bash
sudo coolify-mirror recovery-key create --email you@example.com --telegram 123456789
```

**② Once: the destination** — install rclone and add your Google Drive, S3 bucket or SFTP server (`rclone config`). The tool finds rclone and lets it do the transfer. A folder (another disk, a mount) works without rclone.

```bash
curl https://rclone.org/install.sh | sudo bash && rclone config
```

**③ Every night** — back up, upload, check, delete here, keep the 7 newest there, tell you if it fails:

```bash
sudo coolify-mirror schedule add --at 03:30 --full --to gdrive:coolify-backups --keep-remote 7 --keep-local 0
sudo coolify-mirror notify set --email you@example.com --on failure
```

The same as one command for your own scripts or cron: `sudo coolify-mirror backup --full --to gdrive:coolify-backups --keep-remote 7 --keep-local 0` (exit code 0 = uploaded and checked; on any failure the backup stays on the server). The menu has it all too: **Automatic backups**.

**④ The day the server is lost** — on a new server: install Coolify **of the version in the backup's name** (`coolify-myserver-full-coolify4.5.0-20261027-033000.cmb` → `curl -fsSL https://cdn.coollabs.io/coolify/install.sh | sudo bash -s 4.5.0`), add the same rclone destination (`rclone config` with the same account, or your saved `rclone.conf`), then:

```bash
curl -fsSL https://raw.githubusercontent.com/mtalavi/coolify-mirror/main/install.sh | sudo sh -s restore gdrive:coolify-backups --recovery-key AGE-SECRET-KEY-1…
```

It takes the newest backup of that folder (or a file, or an `https://` address; a folder shared by several servers asks which file), sees whether it is a whole server or apps, restores it, starts everything through Coolify, checks every domain — and the panel answers on the new server's own address. Point your DNS to the new IP and you are back.

| | |
|---|---|
| Encryption | each backup is encrypted to its own key **and** to the recovery key (age X25519); a stolen server or storage account cannot open it |
| Disk space | needs room for one backup while it uploads; deleted here only after the copy is checked (size + checksum via `rclone check`) |
| Cleaning | only this server's backups of the same kind are rotated — other servers sharing the folder, and backups you made by hand, are never touched |
| Schedule | a systemd timer: survives reboots, runs a missed time after the server starts again · `schedule list`, `schedule run NAME`, `schedule remove NAME` |
| Reports | email / Telegram on failure (or every run) · last result in the menu and `schedule list` |
| Iran | Google Drive and Telegram are blocked from servers inside Iran — use an S3 bucket or SFTP inside the country, and email |

## 🗂️ Data backup, incremental and live backup

A whole-server backup carries the image of every app, and the images are often most of its size. On two production servers, images and build cache were 11.3 GB next to 1.8 GB of volumes on one, and 57.6 GB plus 29.75 GB of build cache next to 8.2 GB of volumes on the other. A **data backup** stores only what cannot be downloaded again, so it is a fraction of a full image backup — small enough to upload **every 15 minutes** (incremental) or **within seconds of every change** (live). The restore is the usual one, with the recovery key.

The menu has all three: `sudo coolify-mirror` → **Data backup · live backup** (the whole server or picked projects; once now, on a schedule, incremental, or live).

### Data backup — only what cannot be downloaded again

`--data` stores Coolify's own records and secrets, the volumes, the databases (PostgreSQL, MySQL and MariaDB as native dumps, other engines as files) and the server-side files of each resource. Apps are **not** stored as images: after a restore Coolify builds each app from Git at the same commit and connects it to its data; images from a registry are pulled again. So the new server must reach the apps' Git repositories and registries.

An image is kept only when it could neither be built from Git by Coolify nor pulled from a registry — for example an app whose custom build command is a script (a plain `docker compose … build` is built again from Git like any other), or when Docker Hub cannot be reached at backup time. The backup says what it did:

```
Images: 1 kept (cannot be built or pulled again), 6 left out (2 built from Git by Coolify, 4 pulled from their registry)
```

```bash
sudo coolify-mirror backup --full --data --to gdrive:coolify --keep-remote 7       # the whole server
sudo coolify-mirror backup --project Shop,Blog --data --to gdrive:coolify          # chosen projects (or --domain, --uuid, --all)
sudo coolify-mirror schedule add --at 03:30 --full --data --to gdrive:coolify --keep-remote 7
```

At the destination `--keep-remote N` keeps the newest N backups; `--keep-hourly N`, `--keep-daily N`, `--keep-weekly N` and `--keep-monthly N` also keep the newest of each of the last N hours, days, weeks and months. When the destination is an rclone remote and rclone is missing, it is installed automatically (a pinned version, SHA-256 checked).

### Incremental backup — only what changed, every 15 minutes

`--incremental` (with `--to DEST`) keeps a repository at the destination, `DEST/<host>.cmrepo`. Every backup uploads only what changed since the last one — deduplicated, compressed and encrypted — so it can run all day. Every backup (snapshot) still restores on its own.

```bash
sudo coolify-mirror recovery-key create --email you@example.com                 # first, once
sudo coolify-mirror schedule add --every 15min --full --data --incremental --to gdrive:coolify
sudo coolify-mirror snapshots gdrive:coolify                                     # the backups in the repository
sudo coolify-mirror snapshots gdrive:coolify --check                             # also verify the repository
```

| | |
|---|---|
| Engine | [restic](https://restic.net) (free software, BSD-2), installed automatically (pinned 0.20.0, SHA-256 checked); it reaches the destination through rclone or a local folder |
| Key | the repository password is random; a copy encrypted to the recovery key lies next to the repository (`<host>.cmrepo.key`), so the recovery key alone opens it on any new server. A recovery key must exist first (`recovery-key create`) |
| Short pause | a first pass uploads what changed while the containers run; then containers are paused only for a short final pass |
| Schedule | `--every` takes minutes that divide the hour (1, 2, 5, 10, 15, 20, 30) or hours that divide the day (1, 2, 3, 4, 6, 8, 12), e.g. `--every 2h`; `--at 03:30` still works |
| Kept | without a keep flag: the newest 24, then one per day (7), per week (4), per month (6). Freed space is reclaimed at most once a day; the repository's structure is checked once a week automatically |
| Restore | `restore DEST --recovery-key KEY` restores the newest snapshot through the normal restore; `--snapshot ID` picks another one (IDs from `snapshots DEST --recovery-key KEY` on the new server) |

In the lab the first backup uploaded everything and the second only the change.

### Live backup — what changed, every few seconds

`live add` starts a small systemd service that, again and again, uploads what changed in the volumes and databases to an incremental repository. No container is ever paused. When nothing changed, nothing is uploaded and no snapshot is made. `--data` is implied; without a scope flag it follows the whole server.

```bash
sudo coolify-mirror live add --full --to gdrive-crypt:coolify-live
sudo coolify-mirror live status                # running or not, last check, last change uploaded, failures
sudo coolify-mirror live list
sudo coolify-mirror live remove live           # stops it here; the repository at the destination stays
```

How often it runs follows the destination, by itself:

| Destination | Interval |
|---|---|
| Storage that takes many small writes well: a local disk or folder, SFTP, S3 and S3-compatible, B2, FTP, SMB, WebDAV, Swift, Azure Blob, Google Cloud Storage… | every **15 seconds** |
| Consumer cloud drives: Google Drive, Dropbox, OneDrive and others (they limit requests) | every **2 minutes** |

`--interval` can ask for a longer interval; a shorter one than the floor of the destination is raised to the floor. Wrappers such as an rclone `crypt` remote are looked through: the storage underneath decides.

| `live add` flag | Meaning |
|---|---|
| `--to DEST` | an rclone remote (`name:folder`) or a folder |
| `--name NAME` | the name of this live backup (default `live`) |
| `--interval 30s\|2m\|10m` | a longer interval than the destination's floor |
| `--wal all\|NAMES` | follow PostgreSQL by its write-ahead log (below); off by default |
| `--full` / `--project` / `--domain` / `--uuid` / `--all` | what to follow, as in `backup` |
| `--keep-remote` / `--keep-hourly` / `--keep-daily` / `--keep-weekly` / `--keep-monthly` | what is kept; default: the newest 30, then 24 hourly, 7 daily, 4 weekly |

**Databases.** By default PostgreSQL, MySQL and MariaDB are dumped again only when their write position moved (and at least every 30 minutes); other engines are copied as files.

**`--wal all`** (or a comma list of container names / resource UUIDs) follows PostgreSQL 12 or newer by its write-ahead log instead of dumping it. A small helper container next to the database (same image, same network namespace, named `cm-wal-…`) receives every change as it is written; a base copy is taken once and again daily (or when the log outgrows it). Nothing in the database is changed: no replication slot, no setting, no restart. If the helper falls too far behind, a new base copy is taken; if replication is refused, that database falls back to dumps with a warning. On restore PostgreSQL itself replays the log up to the last received change.

**Status and reports.** `live status` shows whether it runs, the interval and destination class, the last check, the last change uploaded, counts, which databases are followed by their change log, and failures. After 5 failed runs in a row a notification is sent (the same channels as scheduled backups, `notify set`), and another when it works again.

**Restore** is the usual one. On a new server with the same Coolify version and the same rclone destination:

```bash
sudo coolify-mirror restore gdrive-crypt:coolify-live --recovery-key AGE-SECRET-KEY-1…
```

It brings back the newest state at the destination — as if the server had been restarted a moment ago. `--snapshot ID` picks an older one.

**Measured** with an SFTP destination: a row written to PostgreSQL was at the destination 6–8 seconds later; an idle run takes about 2 seconds and uploads nothing. On a production server with 70 containers and 57 GB of images, the data backup of the whole server was 3.1 GB (10 images kept, 45 left out); the second incremental run uploaded 5.8 MB, and a live run to an encrypted Google Drive remote took about 30 seconds.

> [!IMPORTANT]
> Live backup is not synchronous replication: what was written in the last interval before the server died (seconds on fast storage, up to 2 minutes on cloud drives) can be missing. MySQL and MariaDB have no change-log option yet — they are dumped when they change. The first run uploads everything.

---

## ✨ Why

Coolify's own backup covers its database. Moving **one app** to a new server — with its database data, volumes, env vars, domains and the exact built image — is a manual afternoon. Coolify Mirror makes it one menu:

| | |
|---|---|
| 🎯 **Pick by project** | A list like Coolify's dashboard: pick a project and everything in it — apps, databases, services, domains — moves together (space to tick several). One app only: the last line. A database in another project that an app uses (via `DATABASE_URL`, etc.) is found and added for you. |
| 🔒 **Encrypted at rest and in transit** | The whole backup — `APP_KEY`, env vars, SSH keys, tokens, S3 keys, database passwords — is one [age](https://age-encryption.org)-encrypted file (passphrase, scrypt). It travels over **HTTPS with a pinned certificate**; the key and the pin live only in the link's `#fragment`. |
| 🔗 **One share code** | The old server shares the backup over HTTPS for as long as you need, through Coolify's own proxy on port 443 (TLS passthrough) or a direct port, and prints one command with a short share code for the new server. Plain HTTP is never served. |
| 🗄️ **Native database dumps** | PostgreSQL, MySQL and MariaDB are saved with `pg_dumpall` / `mysqldump` while they keep running, and loaded with the same image on the target. |
| 🧾 **Coolify's own format inside** | Every backup also carries Coolify's official *Server Transfer* bundle (`schema_version 1`, made by Coolify's exporter) and the target validates it with Coolify's own validator. |
| ⚡ **No rebuild** | The exact images your app runs are shipped. Dockerfile apps: Coolify logs *“Build step skipped”*. Docker Compose apps: started from those images without cloning or building (Coolify would rebuild them on every deploy). |
| 🧰 **Host dependencies travel too** | Files on the host that custom build/start commands or helper files use (a build policy script under `/data/coolify/ops`, …) and named `docker buildx` builders are carried and restored; system files are checked on the target before anything changes. A selective restore keeps an identical file already on the target and never replaces a different one (it stops before changing anything). |
| ✅ **SUCCESS means it really works** | A resource counts as running only when the services that ran on the source are up, stay healthy for 30 s without restarting, and each domain answers through the local Traefik. `--verify-redeploy` also rebuilds every app once on the target to prove later deploys work. |
| 🌐 **Domains last** | Right before anything starts you can keep or change every domain. |
| 🗂️ **Data, incremental and live backup** | `--data` keeps only what cannot be downloaded again (records, secrets, volumes, databases); Coolify rebuilds the apps from Git. `--incremental` uploads only what changed, every 15 minutes. `live add` uploads changes every 15 seconds to 2 minutes, without pausing anything. [More](#-data-backup-incremental-and-live-backup) |
| ♻️ **Preflight + rollback** | Exact-version check, conflict and domain detection, disk space, bundle validation and a trial import in a rolled-back transaction run **before** anything changes; a failure in the middle puts the target back the way it was. |

### Compared with copying the whole server

The usual way to move Coolify is a script that packs `/data/coolify` and the Docker volumes and unpacks them on the new server over root SSH. That is fine for copying everything onto an empty machine. The differences:

| | Copying the server (tar over SSH) | Coolify Mirror |
|---|---|---|
| What moves | Everything, always | One project, a few resources or the whole server |
| Link between the servers | A root SSH key of the old server on the new one | A share code over HTTPS on port 443, no keys between servers |
| The new server | Files are unpacked over whatever is there | Merged into a Coolify already in use, its other resources untouched (a whole-server restore needs an empty Coolify) |
| Databases | Raw data files, consistent only with Docker stopped | Native dumps while they keep running |
| Coolify version | Not checked | The same version on both servers, the tool says which one to upgrade |
| Before anything changes | A connection test | Disk space, conflicts, domains and a trial import in a rolled-back transaction |
| At the end | Nothing is checked | SUCCESS only when every resource runs as on the source and its domains answer |
| If something fails | No way back | Rollback |

---

## 🚀 Install

Two commands in total. **On the source server**, this installs the tool and opens it:

```bash
curl -fsSL https://raw.githubusercontent.com/mtalavi/coolify-mirror/main/install.sh | sudo sh
```

After the backup it prints **one command for the target server** — paste it there, it installs the tool and restores:

```bash
curl -fsSL https://raw.githubusercontent.com/mtalavi/coolify-mirror/main/install.sh | sudo sh -s restore 203.0.113.10/k7qf-2m9x-pwab-cdef-ghjk-mnpq-rs
```

The last part is the **share code**: the source address and a 128-bit secret. The share token, the TLS key of the share (Ed25519 — the target accepts only that certificate) and the key that unlocks the backup's own key are all derived from it, so nothing else has to be copied. Once sharing stops, the code is useless.

The installer picks `amd64`/`arm64`, downloads the [latest release](https://github.com/mtalavi/coolify-mirror/releases/latest), verifies its SHA-256 and installs `/usr/local/bin/coolify-mirror` (it retries GitHub hiccups). Pin a version with `… | sudo VERSION=v1.5.0 sh`, only install with `NO_RUN=1`.

**After the first install it is a normal command** — no long line any more:

```bash
sudo coolify-mirror                  # the menu
sudo coolify-mirror restore CODE     # restore a share code
sudo coolify-mirror update           # install a new release
coolify-mirror help                  # every command, with examples
```

It works the same with `curl … | sudo sh` on Debian and Ubuntu, whose `sudo` runs piped commands in the background of its own terminal (`use_pty`): the menu reads the keyboard from your terminal.

> [!TIP]
> A target without GitHub access: the source also prints a command that downloads the tool **from the source server itself** over the same pinned connection and restores.

<details>
<summary><b>Build from source</b></summary>

```bash
git clone https://github.com/mtalavi/coolify-mirror && cd coolify-mirror
scripts/build.sh            # → dist/coolify-mirror-linux-{amd64,arm64} + SHA256SUMS
scp dist/coolify-mirror-linux-amd64 root@SERVER:/usr/local/bin/coolify-mirror
```
Needs Go 1.26+. The binaries are static (no CGO) and have no runtime dependencies besides Docker and Coolify on the server.
</details>

---

## 🎬 Walkthrough — every screen

A real move of the `Shop` project (two apps, Redis and Postgres) from an old server to a **brand-new Coolify 4.4.2**, with the released 1.9.1 and the commands above. The screens are not edited; the lab servers use documentation IP addresses.

### On the old server

**1 · Install and start.** One command downloads the release, checks its SHA-256 and opens the menu. It also checks Docker, Coolify and its version (*✓ tested with this version*).

<img src="docs/shots/01-menu.png" width="760" alt="install and main menu">

**2 · Pick the project.** The projects as Coolify's dashboard shows them: main domain, what is inside and whether it runs. Move to the project and press `enter` — its apps, databases, services and domains all come along. Several projects: `space` on each, then `enter`. `/` searches.

<img src="docs/shots/02-select.png" width="760" alt="pick the project">

**3 · Ready to back up.** Before anything starts you see exactly what goes into the backup, project by project, and the settings. **Start the backup** — or *Change the settings* first. **Recommended** pauses containers for the few seconds their data is copied and puts the app's image in the backup, so the new server doesn't build anything ([other modes below](#backup-settings)).

<img src="docs/shots/04-options.png" width="760" alt="ready to back up">

<details>
<summary><b>One app only</b> (the last line: <i>Pick single apps instead</i>)</summary>

<br>The list then shows every resource on its own. A database the picked app uses through `DATABASE_URL` (also from another project) is found by itself — answer **Yes** and it comes along.

<img src="docs/shots/03-deps.png" width="760" alt="dependencies">

</details>

**4 · Live progress** — every step with ✓, sizes, speed and time left. Databases are dumped with their own tools while they keep running.

<img src="docs/shots/05-progress.png" width="760" alt="backup progress">

**5 · Done — now share it.** The backup is one encrypted file. Choose **Share a link through Coolify's proxy on port 443** — that port is already open.

<img src="docs/shots/06-done.png" width="760" alt="backup complete">

**6 · The command for the new server.** The green line is all the new server needs: it installs the tool and restores the **share code** at its end. Below it: the bare code with the short command for a server that already has the tool, and a fallback that fetches the tool from this server when the new one can't reach GitHub. This screen shows the download live; `b` keeps sharing in the background for 24 h.

<img src="docs/shots/07-share.png" width="760" alt="share code">

### On the new server

**7 · Paste the command.** The tool installs, connects to the old server (it accepts only that server's certificate), downloads — resumable — and verifies every checksum **before** anything changes.

<img src="docs/shots/08-paste.png" width="760" alt="paste the command">

**8 · Check, then confirm.** It tries the encryption with this Coolify and runs the whole import once in a transaction that is rolled back. Then it lists what will be added, with anything to know — and waits for your **Yes**.

<img src="docs/shots/10-confirm.png" width="760" alt="confirm the restore">

**9 · Restore, then domains — last.** Files, volumes, images and database dumps are restored and the resources are added to Coolify in one transaction. Then each domain: `enter` keeps it, or type a new one (several: comma-separated; empty: none). A Docker Compose service that had no domain is marked *(had no domain)*; taking a domain off one service and giving it to such a service (often a worker or a backup job) asks first.

<img src="docs/shots/12-domains.png" width="760" alt="restore and domains">

**10 · Running — and proven.** Coolify itself starts everything. The tool then checks the real state: the same services as on the old server, every container stable for 30 s, every domain answering through the proxy. Anything else would end as *Restored, but NOT operational* with the reason.

<img src="docs/shots/13-complete.png" width="760" alt="restore complete">

Refresh Coolify — the project is there with its environments, variables, storages, tags, scheduled tasks and backups.

### Afterwards · free the disk space (both servers)

Nothing is deleted behind your back. `sudo coolify-mirror` → **Saved files & disk space** shows what the tool keeps on the server and asks what to clean up: **All backups** (only the ready backups — made here or downloaded) or **Everything kept here** (also safety copies, old volumes and logs).

<img src="docs/shots/14-files.png" width="760" alt="saved files">

In **All backups** the first line, **ALL**, takes every backup at once — or press `enter` on one, or tick several with `space`, then `enter`.

<img src="docs/shots/16-all-backups.png" width="760" alt="all backups">

Every deletion lists what goes and needs a **Yes** (the default is *No*):

<img src="docs/shots/17-delete.png" width="760" alt="confirm delete">

<img src="docs/shots/18-freed.png" width="760" alt="space freed">

| Kind | Where | What | Delete it when |
|---|---|---|---|
| `backup` | old server | backups made here (`.cmb` + key) — the apps inside are named | the new server has restored it |
| `download` | new server | a downloaded backup whose restore did not finish (removed automatically after a successful one) | you won't restore it again |
| `unfinished` | both | interrupted backups / downloads (`.part`) | any time |
| `safety copy` | new server | `pre-restore-*` (previous Coolify database + `.env`), `replaced-*` (folders a restore replaced) | everything works |
| `old volume` | new server | `<name>.cm-old-<time>` — previous data of a volume that already existed | everything works |
| `logs`, `leftover` | both | logs of earlier runs, remains of interrupted runs | any time |

**ALL** leaves anything in use alone and deletes the rest. In use means: a backup or restore is running, a container uses the volume, or the backup is being shared from another menu window. A backup shared in the background is unshared first. Only the tool's own folder (`/data/coolify-mirror`) and its own `*.cm-old-*` volumes are ever touched. Without the menu: `coolify-mirror files`, `coolify-mirror files delete --backups`.

<details>
<summary>The built-in guide (<i>How it works</i> in the menu)</summary>

<img src="docs/shots/15-guide.png" width="760" alt="How it works">
</details>

<a id="backup-settings"></a>
<details>
<summary><b>Backup settings</b> (<i>Change the settings</i>)</summary>

| Consistency | What happens |
|---|---|
| **Pause** *(default)* | Containers using a volume are paused for the seconds it takes to copy it. Databases are dumped live and never paused. |
| **Stop** | Stopped and started again — safest, a short downtime. |
| **Live** | Nothing is touched; databases may be copied mid-write. |

| Images | What happens on the new server |
|---|---|
| **Application images** *(default)* | Apps built by Coolify start from the shipped image — no rebuild. Public images (postgres, wordpress…) are pulled. |
| **All images** | Everything is in the file — works without internet / Docker Hub. Bigger file. |
| **Only what cannot be built or pulled again** (data backup, `--data`) | Coolify builds apps from Git at the same commit and pulls registry images; only images that can come back neither way are in the file. Small and still complete. |
| **No images** | Smallest file; Coolify pulls everything and **rebuilds** apps from Git. |
</details>

---

## 🧠 How it works

```mermaid
flowchart LR
  subgraph S[Source server]
    A[Coolify DB<br/>rows of the picked resources] --> P
    B[Volumes + bind folders<br/>paused while copied] --> P
    C[Images<br/>docker save] --> P
    E[PostgreSQL / MySQL / MariaDB<br/>pg_dumpall · mysqldump] --> P
    O[Coolify's own transfer bundle<br/>schema_version 1] --> P
    P[[tar → zstd → age]] --> F[(backup.cmb)]
    F --> H{{temporary HTTPS link<br/>pinned self-signed cert}}
  end
  H -- "link + #key" --> D
  subgraph T[Target server]
    D[download · resume · verify] --> Q[preflight<br/>same version · conflicts · space<br/>Coolify validates the bundle]
    Q --> R[trial import<br/>in a rolled-back transaction]
    R --> X[restore files, volumes, images<br/>load database dumps]
    X --> I[import rows<br/>new IDs · re-encrypted secrets]
    I --> N[your domains]
    N --> Z[Coolify starts everything]
    Z --> V[verify: services · health 30 s<br/>domains through the proxy<br/>build dependencies · optional rebuild]
  end
```

**Selective backup** (one or more resources) exports their rows from Coolify's Postgres — application, service, database, environment variables, storages, tags, scheduled tasks, backup schedules, S3, keys, GitHub App, secret manager links (Vault, Doppler, Infisical — Coolify 4.4), deployment snapshot — plus their volumes, file mounts and images. On restore, every row gets a fresh ID, every encrypted value (env vars, passwords, keys) is decrypted with the source key and re-encrypted with the target's `APP_KEY`, and the import runs in **one transaction**.

**Full backup** takes the whole Coolify: database dump, `.env` (including `APP_KEY`), SSH keys, proxy config and certificates, and every resource's data. A full restore is only allowed onto a **fresh, empty** Coolify; it still makes a safety copy and rolls back on any error. The panel's address and public IPs belong to the machine, not to the backup: the target keeps its own (or the one you choose), Coolify rebuilds the proxy route of its panel, and the restore checks that the panel answers on port 8000 and on its address. To move resources into a Coolify that already has projects, use a selective backup — it merges.

**Databases.** PostgreSQL, MySQL and MariaDB containers (standalone or inside a service) are saved with their native dump tool while they run. On restore their data volume is created empty, initialised by the same image with the same credentials in a temporary container (no network), the dump is loaded, and only then does Coolify start the real container. Other engines (Redis, MongoDB, ClickHouse, SQLite on Coolify 4.4, InfluxDB 2 on Coolify 4.8…) are copied as files with the chosen consistency mode. A SQLite database connected to an app is added with the app and its shared volume is saved once.

**Coolify's official format.** Coolify 4.3.23 and later ship an (internal) *Server Transfer* exporter/importer. It moves the Coolify records of a remote server between instances, but no data, and refuses the Coolify host itself. Every backup embeds that official bundle, produced by Coolify's own exporter code for the selected resources, and the target checks it with Coolify's `ServerTransferBundle::validate` and shows Coolify's own warnings (webhook URLs, credentials to refresh). The rows themselves are imported by this tool, because the official importer always creates a new server record instead of using the target's localhost.

| | Selective | Full |
|---|---|---|
| Use it for | moving / cloning projects | moving a whole server |
| Target Coolify | any — merges, existing resources are kept | **fresh and empty only** |
| Logins | target's users | source's users, API tokens, settings |
| Same resource already there | restore as copy, or skip | — |

---

## ⌨️ Command line

Everything in the menu also works headless, for scripts:

```bash
coolify-mirror list                                     # projects, resources and domains
coolify-mirror backup --project Shop,Blog               # whole projects (a name, name/env or a domain)
coolify-mirror backup --domain shop.com,blog.com        # single resources (+ dependencies)
coolify-mirror backup --all                             # every resource
coolify-mirror backup --full                            # the whole Coolify
coolify-mirror backup --domain shop.com --serve --mode proxy
coolify-mirror serve FILE.cmb --detach                  # share for 24 h in the background
coolify-mirror restore 203.0.113.10/k7qf-2m9x-…       # share code (in a terminal: the menu's restore)
coolify-mirror restore 203.0.113.10/k7qf-2m9x-… --yes # no questions
coolify-mirror restore FILE.cmb --key KEY --yes \
  --set-domain shop.com=shop.new.com --set-domain www.shop.com=-
coolify-mirror restore FULL-CODE --yes --panel-url keep # whole server: keep this panel's address (default)
coolify-mirror repair-panel [URL|-]                     # panel unreachable after an older whole-server restore
coolify-mirror recovery-key create --email you@example.com  # the key that opens every backup anywhere
coolify-mirror backup --full --to gdrive:coolify --keep-remote 7 --keep-local 0   # off-site: upload, check, free the disk
coolify-mirror schedule add --at 03:30 --full --to gdrive:coolify --keep-remote 7 # every night (systemd timer)
coolify-mirror restore gdrive:coolify --recovery-key AGE-SECRET-KEY-1…           # newest backup, on a new server
coolify-mirror backup --full --data --to gdrive:coolify                          # data only: apps come back from Git
coolify-mirror schedule add --every 15min --full --data --incremental --to gdrive:coolify  # only what changed, all day
coolify-mirror snapshots gdrive:coolify [--recovery-key KEY] [--check]           # the backups of an incremental repository
coolify-mirror restore gdrive:coolify --recovery-key AGE-SECRET-KEY-1… --snapshot ID   # an older snapshot
coolify-mirror live add --full --to gdrive-crypt:coolify-live                    # live backup (systemd service)
coolify-mirror live status | live list | live remove NAME                        # its state, or stop it
coolify-mirror start-all                                # start anything stopped (compose apps from their images)
coolify-mirror update                                   # install the latest release (SHA-256 checked)
coolify-mirror files                                    # what the tool keeps here, with sizes
coolify-mirror files delete NAME… | --backups | --all [--yes]   # free the disk space
```

<details>
<summary><b>All flags</b></summary>

| Command | Flag | Meaning |
|---|---|---|
| `backup` | `--project p,q` / `--domain a,b` / `--uuid u` / `--all` / `--full` | what to back up (`--project`: everything in the project; its name, `name/environment` or one of its domains) |
| | `--no-deps` | don't add databases/services the apps depend on |
| | `--consistency pause\|stop\|live` | see the table above |
| | `--images apps\|all\|needed\|none` | see the table above (`needed` = what `--data` keeps) |
| | `--data` | a data backup: records, secrets, volumes and databases; apps are rebuilt from Git, images kept only when they cannot be built or pulled again |
| | `--include-backups` | full: also `/data/coolify/backups` |
| | `--output DIR` | default `/data/coolify-mirror/backups` |
| | `--serve --mode proxy\|direct --port 8123 --host IP --open-firewall` | share right after (HTTPS; proxy = port 443) |
| | `--to DEST --keep-remote N --keep-local N --notify failure\|always\|never` | off-site: upload to an rclone remote (`name:folder`) or a folder, check it, keep N there (default 7) and N here (default 0) |
| | `--keep-hourly N --keep-daily N --keep-weekly N --keep-monthly N` | with `--to`: also keep the newest of each of the last N hours, days, weeks, months |
| | `--incremental` | with `--to`: a repository at the destination (`DEST/<host>.cmrepo`); only what changed is uploaded, every snapshot restores on its own. Kept by default: newest 24, then 7 daily, 4 weekly, 6 monthly |
| `recovery-key` | `create [--email A] [--telegram ID]` · `show` · `add age1…` · `send KEY` · `remove` | the key that opens every new backup on any server |
| `schedule` | `add --at 03:30 [--name N] <backup flags with --to>` · `list` · `run NAME` · `remove NAME` | backups on a systemd timer |
| | `add --every 15min\|2h …` | every few minutes (1, 2, 5, 10, 15, 20, 30) or hours (1, 2, 3, 4, 6, 8, 12) instead of `--at` |
| `snapshots` | `DEST [--recovery-key KEY] [--check]` | the backups of an incremental repository; `--check` verifies it |
| `live` | `add <scope flags> --to DEST [--name N] [--interval 30s] [--wal all\|NAMES] [--keep-…]` · `list` · `status [NAME]` · `remove NAME` | live backup: a systemd service that uploads what changed every 15 s (fast storage) or 2 min (cloud drives) |
| `notify` | `set --email A --telegram ID [--on failure\|always\|never] [--smtp-host …] [--telegram-token …]` · `test` · `show` · `off` | where reports and the recovery key go (Coolify's mail / Telegram settings by default) |
| `serve` | `--key`, `--mode`, `--port`, `--host`, `--open-firewall`, `--detach`, `--ttl 24h` | share an existing file |
| `restore` | `CODE` / link / file | a share code `HOST[:PORT]/xxxx-…`, a full link, or a `.cmb` file |
| | `--key KEY` | for a file (or a link without `#key=`) |
| | `--recovery-key KEY` / `--recovery-key-file F` | open a backup made with a recovery key; the source may be an rclone path (`gdrive:folder` = its newest backup), a folder or an `https://` address |
| | `--snapshot ID` | an incremental or live repository: this snapshot instead of the newest (see `snapshots DEST`) |
| | `--yes` | no questions |
| | `--on-conflict copy\|skip` | resource already exists here |
| | `--team ID` | target team (selective) |
| | `--set-domain OLD=NEW` | change a domain; `NEW` = `-` removes it (repeatable) |
| | `--no-start` | restore but don't start |
| | `--verify-redeploy` | after starting, rebuild every app Coolify builds (same commit, no cache) and check it again |
| | `--keep-download` | keep the downloaded file |
| | `--panel-url keep\|source\|none\|URL` | whole-server restore: the address of this Coolify panel (`keep` = this server's own, the default) |
| `repair-panel` | `[URL\|-]` | after a whole-server restore made with a version before 1.9.7: this server's IPs and panel address back, Coolify rebuilds the panel's proxy route, then it checks the panel answers |
| `files` | `delete NAME…` / `--backups` / `--all` / `--yes` | list, or delete, saved backups, downloads, safety copies, old volumes, logs (`--backups`: every backup not in use) |
</details>

---

## 🛡️ Safety

- **Everything sensitive is encrypted.** The backup is a single age-encrypted file (random 130-bit passphrase, scrypt): `APP_KEY`, environment variables and secrets, API tokens, private SSH keys, GitHub/GitLab app credentials, S3 access/secret keys, database users, passwords and connection strings, webhook secrets and registry logins never exist unencrypted outside the two servers. The key is written only to `<file>.key` (mode 600) and the link's `#fragment`.
- **No plain HTTP.** Shares are HTTPS only. The certificate's Ed25519 key is derived from the share code's 128-bit secret, so the downloader accepts exactly that public key (a mismatch aborts). Through Coolify's proxy the TLS connection is passed through untouched (SNI routing), so it ends in this tool, not in Traefik. The code does not contain the backup key: the target fetches it, encrypted with the code, from the running share. Sharing stops when you quit (or after `--ttl`, 24 h max in the background).
- **Same Coolify version only.** Restores require exactly the same Coolify version on both servers; the message says which server to upgrade to which version.
- **Coolify updates are checked, not trusted.** See below.
- **Full restore only onto an empty Coolify.** A target with projects, resources, extra servers or S3 storages is refused — use a selective (merge) restore.
- **Mandatory preflight.** Version, disk space, Coolify's bundle validation, conflicts (same resources, volumes, host folders, domains) and a trial import in a rolled-back transaction run before anything is written. `--yes` only skips the confirmation, never these checks.
- **Verified result.** `SUCCESS` is printed only when every restored resource runs like on the source and its domains answer through the proxy; build dependencies on the host are checked too. A resource held back by a domain clash or failing any check makes the restore end with *NOT operational* and exit code 1.
- **Rollback.** Selective: everything created is removed if the import fails (including parent folders it created). Full: the previous Coolify database and `.env` are restored and its containers started again.
- **Nothing is deleted.** Volumes that already exist on the target keep their old data in `<name>.cm-old-<time>`; replaced folders go to `/data/coolify-mirror/replaced-<time>`. They stay until you delete them in *Saved files & disk space*.
- **One run at a time.** A lock prevents two backups/restores on a server. Paused containers are always resumed — even after `Ctrl+C` or a crash.
- **Logs** of every run: `/data/coolify-mirror/logs/` (no secrets).

> [!IMPORTANT]
> Run it inside `tmux`/`screen` on big servers so an SSH disconnect doesn't interrupt a long copy.

---

## 🔄 Coolify updates

Coolify ships often, and the tool relies on parts of it (database tables, PHP classes and methods). So:

- **Before every backup and restore** it checks that this Coolify still has everything it needs — every class and method (probed inside Coolify) and every table and reference column. A missing essential part stops it **before anything changes**, naming exactly what is missing. A missing optional part makes that feature fall back to the safe path (e.g. Coolify deploys a compose app itself), and says so.
- **Schema drift is reported at backup time:** a table Coolify added that holds data of the selected resources, or a reference column this version doesn't know, is listed instead of being lost silently. New plain columns travel automatically.
- **Every new Coolify release is tested automatically.** A daily workflow ([`compat.yml`](.github/workflows/compat.yml)) installs it on two fresh servers, migrates real resources (a git compose app, Postgres with data, an image app with a volume and a domain) with a share code and compares everything ([`lab/e2e.sh`](lab/e2e.sh)). The result goes to `compat.json` on the `compat` branch; a failure opens an issue and a later pass closes it. A test whose servers could not even be prepared (Docker, install) publishes nothing and runs again the next day.
- **The tool reads that result:** next to the Coolify version it shows *tested* or *not tested yet*; on a version that failed, backups still work but a restore is refused with a clear message; an untested one only warns — the trial import, rollback and result verification run regardless.
- **It works:** Coolify 4.4 renamed containers and removed an internal method the tool used. The daily test caught it on 4.4.1 the day that version came out ([#18](https://github.com/mtalavi/coolify-mirror/issues/18)), and 1.9.0 supports 4.4 two days after Coolify released it.
- **`coolify-mirror update`** installs a new release; the menu says when one exists. Turn off Coolify's auto-update on both servers while you migrate.

---

## ⚠️ Limitations

- Coolify **v4.3, v4.4, v4.5, v4.6 and v4.7** (tested with 4.3.23, 4.3.24, 4.4.2, 4.4.6, 4.4.7, 4.5.0, 4.5.1, 4.5.3, 4.6.0, 4.7.0, 4.7.3, 4.7.5, 4.7.6, 4.7.7, 4.7.8, 4.7.9, 4.7.10, 4.7.11 and 4.7.13); both servers must run **exactly the same** version (upgrade the older one first).
- MySQL/MariaDB dumps contain the user databases; extra database users created by hand (beyond the image's `MYSQL_USER`) are not recreated. PostgreSQL dumps include all roles.
- Selective restores merge resources into the target team; they do not copy source users, team memberships or API tokens. Recreate any per-resource access grants on the target. Whole-server restores carry the database, including Coolify 4.6 token scopes and paused state.
- Coolify 4.7 resource-specific vulnerability policies and ignores are carried. Inherited instance/team/server policies and team-wide ignores remain the target's in a selective restore; review those settings before deploying. Scan history is not carried selectively. Full restores carry the database.
- Resources running on **remote servers**, **preview deployments** and **Swarm** are not part of a selective backup.
- **Subdomains of a moved domain** (a `HostRegexp` rule or a `*.` wildcard) are moved too, but their DNS record and certificate are yours to add: the restore shows them in a red warning at the end.
- **GitHub webhooks**, **DNS** and **scheduled tasks/backups** still point to / run on the old server — switch them when you move. Cloudflare DNS records that Coolify 4.4 manages are not carried by a selective backup (they point at the old server); create them again from the resource's Domains page.
- Coolify 4.4 only connects to private addresses (an S3 or a secret manager on your LAN) that are allowed under *Settings → Advanced*. That is a server setting, not part of a selective backup — the restore names any such address before you confirm, so you can allow it on the new server first.
- Different CPU architecture (amd64 → arm64): shipped images can't be used, Coolify rebuilds.
- A **data backup** leaves out images that Coolify can build from Git or pull again, so the new server must reach those repositories and registries. A **live backup** is not synchronous replication: what was written in the last interval (seconds on fast storage, up to 2 minutes on cloud drives) before the server died can be missing; MySQL and MariaDB have no change-log option yet.
- Host dependencies are found in Coolify's settings and the resource's folder on the source. A host file referenced only from inside the git repository can't be seen; `--verify-redeploy` proves (or disproves) the build on the target.
- Coolify builds Docker Compose applications on every deploy (it clones the repository even when the images are there). After a restore the tool starts them from the shipped images instead — with the compose file and `.env` Coolify generates for the target and Coolify's own start command — so a slow or offline target is no problem. Later deploys are Coolify's again, which is why build dependencies are carried and checked too.

---

## 🧪 Tested

**Coolify 4.7.11 / Mirror 1.11.1:** Coolify 4.7.11 (2026-12-14) also checks the address of every backup storage (S3, SFTP) when it validates a backup, so one storage on a private address, such as a MinIO on the local network, or one whose host name does not resolve, stopped the whole restore. The restore now goes on and names the storage in a warning with what to do; Coolify itself refuses to connect to it until the address is allowed in its settings. Every other objection of Coolify still stops a restore. Built with Go 1.26.12, which fixes three security issues in its HTTP library. The selective, off-site, data, incremental and live backup labs run on fresh 4.7.11 installs.

**Coolify 4.7.7–4.7.10 / Mirror 1.10.6:** Coolify 4.7.7 to 4.7.10 (2026-11-25 to 2026-11-28) add compose `include` files (Coolify saves them merged into one compose file), short-syntax volumes that take their host path from a variable (`local_file_volumes.variable_fs_path`), a foreign key from database backup executions to their schedule, an encrypted basic-auth password, per-service compose networks and Traefik 3.8 for new proxies. None of it changes what coolify-mirror reads or writes: both servers still run the same version, the mounted path of a file storage is the one backed up, execution history is not part of a selective restore, and encrypted values are re-encrypted generically. The selective and full off-site recovery lab passed on fresh installs of each version with the unchanged 1.10.6 binary, so no new release was needed.

**Coolify 4.7.6 / Mirror 1.10.4:** Coolify 4.7.6 updates the panel image (PHP, nginx, PHP-FPM bound to loopback) and changes neither the database nor the application code. The same selective and full off-site recovery lab passed on fresh 4.7.6 installs with the unchanged 1.10.4 binary, so no new release was needed.

**Coolify 4.7.5 / Mirror 1.10.4:** selective and full off-site recovery are verified on fresh Coolify installs, now including a MariaDB account added after the database's first start. Selective restores carry every destination linked to a database or volume backup schedule. The lab verifies the primary and secondary destinations, IPv6 SFTP settings and the full recovery of a legacy paused token. See the [4.7.5 validation report](docs/testing-4.7.5.md).

**Coolify 4.7.3 / Mirror 1.10.2:** the existing real selective and off-site full-restore lab now also checks SFTP destination SSH-key dependencies, stored host pins, disabled database schedules, multiline values including their trailing newline, and resource vulnerability policies/ignores. See the [4.7.3 validation report](docs/testing-4.7.3.md) for results and boundaries.

**Coolify 4.6.0 / Mirror 1.10.1:** selective migration and whole-server recovery from SFTP on fresh Coolify installs, using the existing daily lab. The added checks compare database contents as well as row counts, decrypt HTTPS Git credentials through Laravel on the target, preserve locked environment variables, and verify that full restores keep scoped API tokens paused while selective restores do not copy source tokens. See the [test report](docs/testing-4.6.0.md) for commands, evidence and limits.

The [walkthrough](#-walkthrough--every-screen) is a real run of the released 1.9.1: the one-line installer on both servers, a whole project (two apps, Redis and Postgres) moved to a freshly installed Coolify 4.4.2 through port 443, verified and running in 2m30s, then every backup deleted with **ALL**. Automatically, for every new Coolify release: [`lab/e2e.sh`](lab/e2e.sh) (two fresh servers, official installer, a git compose app + Postgres + an image app with a volume and domains, backup → share code → restore, data compared through the proxy) — passing on 4.5.0, 4.4.7 and 4.3.24 (1.9.5), 4.4.7 and 4.3.24 (1.9.4), 4.4.6 (1.9.3), 4.4.2 (1.9.0) and on 4.3.23 (1.5.0 to 1.8.1; 1.9.0 was checked on 4.3.23 by hand: five resources in three projects, the compose app started without a build). On Coolify 4.4.2 by hand: a SQLite database connected to an app and an app reading its secrets from HashiCorp Vault, moved through port 443 (321 SQLite rows, the Vault secret resolved on the new server once its address was allowed — the tool named it before the restore), restored a second time as a copy (the secret manager reused), and a whole-server move of five resources onto a fresh 4.4.2 (the compose app started from the restored images, every row and secret identical). By hand on real Coolify 4.3.23 installs (lab in [`lab/`](lab)): **a real migration with zero manual fixes** — healthy source → new backup → freshly installed Coolify → selective and full restore with `--verify-redeploy` (a multi-service compose app whose build uses a host policy script and a named buildx builder, a Dockerfile app, an image app, WordPress + MariaDB, Postgres): `SUCCESS`, the same secrets, volume data and database rows as the source, every domain answering through Traefik, and a full rebuild on the target; merge into an existing Coolify without touching its other resources; an app that exits and one that turns unhealthy after the restore reported as *NOT operational*; rollback leaving the target exactly as before; backups made by 1.2.0. Also: native Postgres/MariaDB dumps (identical row counts and checksums after restore), HTTPS share through Traefik passthrough with pin check (a wrong pin is refused, plain HTTP gets nothing), full restore refused on a non-empty Coolify and accepted on a fresh one, Postgres/MariaDB/Redis data, WordPress, compose apps, Git apps without rebuild, copies next to originals (a single-container app restored as a copy is checked under its new name), saved-file cleanup on both servers (all backups at once, some, or one; a backup shared in the background is unshared first; one shared from another window and a volume in use are refused), restore into a fresh never-used Coolify, full server restore with rollback (fault injection), interrupted backups, domain changes at the end, plus unit tests for Laravel encryption, the archive format, the import planner and resumable downloads.

---

## 📝 Changelog

Every release with its binaries and checksums: [Releases](https://github.com/mtalavi/coolify-mirror/releases).

- **1.11.3** · 2026-12-23 — **Whole-server restores without internet.** A container can keep running after its image was removed from the server, for example by a cleanup. Docker then shows only an ID, and the backup skipped that image with a short note, even when the image was there again under its name. A whole-server restore stopped when it wanted to start that database to load its dump. The backup now also looks the image up by its name, and if it is really gone it says plainly that the backup is incomplete and what to do. The same whole-server restore on a server without internet showed a second case: an image pinned to a digest (postgres:17@sha256:…) lost its name when it was loaded, so Docker tried to download it. The restore now names it again. Two more cases came up in the same test and are fixed: an image whose name had moved to a newer build gets its name back, and a database that reads its password from a file (POSTGRES_PASSWORD_FILE) can be loaded on the new server. After that, two production servers with 14 and 31 resources were restored completely on isolated servers without internet.
- **1.11.2** · 2026-12-16 — **Databases that name a client host.** Some stacks give their database container the same settings as the app, including the address the app connects to. Coolify's Plane template does this (PGHOST=plane-db), so the PostgreSQL dump stopped with "no password supplied", and loading such a dump on a restore would have failed too. Every database command now talks to the server in its own container, for PostgreSQL, MySQL and MariaDB, in full, data, incremental and live backups and in restores. ([#58](https://github.com/mtalavi/coolify-mirror/issues/58))
- **1.11.1** · 2026-12-16 — **Coolify 4.7.11.** Coolify 4.7.11 (2026-12-14) also checks the address of every backup storage (S3, SFTP) when it validates a backup, so one storage on a private address, such as a MinIO on the local network, or one whose host name does not resolve, stopped the whole restore. The restore now goes on and names the storage in a warning with what to do; Coolify itself refuses to connect to it until the address is allowed in its settings. Every other objection of Coolify still stops a restore. Built with Go 1.26.12, which fixes three security issues in its HTTP library.
- **1.11.0** · 2026-12-09 — **Data backup, incremental backup and live backup.** Data backup (--data) stores only what cannot be downloaded again, incremental backup (--incremental) uploads only what changed, and live backup (live add) follows every change within seconds or minutes without pausing a container. PostgreSQL can be followed by its write-ahead log (--wal). Restores work from any snapshot with the recovery key.
- **1.10.7** · 2026-11-30 — **Ready for Coolify 4.8.** Ready for Coolify 4.8 (checked against 4.8.0-rc.1), with no change for 4.7 and older. InfluxDB 2 databases are part of a selective backup: their data and config volumes are copied while the container is frozen, so the same users and admin token come back and the password and token are re-encrypted for the new server. The template history of a service (Coolify's revert) moves with its service. An existing (external) Docker volume keeps its name, and a copy on the same server shares it instead of overwriting the original's data. Applications with several replicas are found and checked after the start. A coolify.json key already used in the target environment is cleared with a note. The real restore lab seeds all of this on 4.8.0-rc.1 (500 InfluxDB points read back with the restored token) and still passes on 4.7.10.
- **1.10.6** · 2026-11-23 — **Subdomain routes move too.** Routes for every subdomain move with the domain. A raw compose file that routes its customers' subdomains with a pattern, such as the Traefik rule HostRegexp(`^[a-z0-9-]+[.]shop[.]com$`), kept pointing at the old domain after `--set-domain shop.com=new.shop.com`, so every customer address stopped answering on the new server. The pattern now moves too (dots written as `[.]`, `\.` or `\\.`), as do `*.shop.com` wildcards; other subdomains and names that already moved stay as they are. When such a route moves, the restore ends with a red warning: the new `*.new.shop.com` needs a DNS record pointing to this server and a certificate that covers it (Cloudflare's free certificate covers only one level below the zone), with the exact steps. The real restore lab now routes a subdomain this way and checks it after the move.
- **1.10.5** · 2026-11-23 — **Raw compose applications.** Docker Compose applications with a raw compose deployment (the file used as it is, often with images named after the commit and settings in env files on the server) now start from the restored images like the others. Before, they were handed to Coolify, which ran their build on the new server; a build that needs the old server or a registry the new server cannot reach failed the restore. `--set-domain` now also moves the domains written in a raw compose file (Traefik and Caddy labels), in the application's variables and in its env files on the server. A failed deployment shows the error from Coolify's deployment log instead of only pointing at it. The real restore lab now includes such an application, whose build is made to fail on the target.
- **1.10.4** · 2026-11-17 — **Audit release for Coolify 4.7.5.** MySQL and MariaDB dumps now carry the accounts added after the database's first start, with their passwords, roles and grants (before, only the users from the image's environment came back). A scheduled backup can no longer upload into the folder it is written to (which deleted every copy), reports every failure by email or Telegram, waits for a backup or restore that is still running, and refuses invalid options when the schedule is added. Restoring from a folder shared by several servers or by full and app backups asks for the file instead of taking another server's backup. rclone paths such as `gdrive:2026/backups` work. Built with Go 1.26.11, which fixes 17 security issues in Go's HTTP and TLS code used by the share server; a weekly vulnerability check now runs in CI.
- **1.10.3** · 2026-11-15 — **Coolify 4.7.5 verified.** Selective restores now carry all destinations of scheduled database and volume backups, including secondary SFTP destinations and their SSH keys. Real restore tests cover those links, IPv6 SFTP settings and legacy API token scopes.
- **1.10.2** · 2026-11-10 — **Coolify 4.7.3.** Selective restores carry SFTP destination SSH keys and remap their references, inserting keys before storages. Resource-specific vulnerability policies and ignores move with their resources; inherited instance/team/server policy remains the target's. Tests cover these settings and multiline secret preservation. The existing backup format and same-version requirement are unchanged.
- **1.10.1** · 2026-11-04 — **Coolify 4.6.0 verified.** Adds the newer tested versions to the built-in compatibility list, expands the real backup/restore lab with encrypted Git credentials, hidden environment variables, scoped/paused API tokens and database-content checksums, and documents the results. Fixes a legacy HTTPS link whose certificate pin starts with `+` being rejected after URL parsing; exact certificate pinning stays enforced.
- **1.10.0** · 2026-10-27 — **Automatic off-site backups.** Every night (or from your own script) a whole-server backup goes to Google Drive, S3, SFTP, Dropbox or a folder through rclone, is checked there and only then deleted here; the newest N are kept there and N here. Each backup is also encrypted to a recovery key that is shown once and can be sent to you by email or Telegram, so it opens on any new server: `restore gdrive:folder --recovery-key …` takes the newest backup and brings the whole server back. Backup file names now carry the Coolify version they need. Restore also takes a folder, an rclone path or an https:// address; failures are reported by email or Telegram.
- **1.9.7** · 2026-10-26 — **Whole-server restore keeps its panel; copy with one key.** A whole-server restore carried the old server's panel address and IPs, so the new panel answered only on the old domain (“not registered” on its own). The panel now keeps this server's address (or the one you choose), Coolify rebuilds its proxy route, and the restore checks the panel answers. `sudo coolify-mirror repair-panel` fixes a server restored with an older version. Press `c` on the share screen to copy the command to your own clipboard (`s`: the short one); the last restore question now says plainly that No keeps everything running; `coolify-mirror help` starts with the everyday commands; an identical `docker-compose.custom.yml` no longer warns. The daily test now also moves a whole server.
- **1.9.6** · 2026-10-26 — **No hang with sudo.** The menu no longer hangs after the banner when it is started with `curl … | sudo sh` on Debian 12 or Ubuntu: sudo's `use_pty` put it in the background of a terminal that gets no keyboard, so the system stopped it. It now reads the keyboard from your own terminal. A Docker daemon that does not answer ends with a clear message after 30 s instead of a silent wait, and the log names any command that runs longer than 10 s.
- **1.9.5** · 2026-10-25 — **Coolify 4.5.** Works with Coolify 4.5.0 (tested on two freshly installed servers, and again on 4.4.7 and 4.3.24). Coolify 4.5 changed its own Server Transfer exporter; backups carry Coolify's transfer bundle again, and the daily test now fails when a backup comes without it. Secrets that Coolify 4.5 encrypts at rest are re-encrypted for the new server like every other secret. The website answers the common migration questions and has a summary for AI assistants (`llms.txt`).
- **1.9.4** · 2026-10-22 — **Coolify 4.4.7 and 4.3.24.** Tested with Coolify's security releases 4.4.7 and 4.3.24: a full move on two freshly installed servers for each. Update both servers to the same release before a move; Coolify's `patch.sh` takes every line to its fix release. The daily test's servers now always get the cpu cgroup controller: without it Docker there could not start containers with a CPU weight, which had wrongly marked 4.3.24 as failed on the test host.
- **1.9.3** · 2026-10-12 — **Coolify 4.4.6, and a sturdier daily test.** Tested with Coolify 4.4.6. A failed daily test no longer stops backups (only restores), and a test whose servers could not even start is no longer published as a failure — that had wrongly marked 4.4.6 as failed.
- **1.9.2** · 2026-10-08 — **Tidier lists.** Domains without the container port (`vemela.app`, not `vemela.app:3000`), and `list` and `files` columns that stay aligned with long names — found in a test on a real 20-project server.
- **1.9.1** · 2026-10-08 — **A clear compatibility line.** No more "did not work" warning from an older version under "✓ tested" when this release was tested with that Coolify.
- **1.9.0** · 2026-10-08 — **Coolify 4.4.** Works with Coolify 4.4 (tested on 4.4.2 and 4.3.23): Compose apps start from the restored images again, SQLite databases and secret-manager links (Vault, Doppler, Infisical) move with their apps, and a whole-server move no longer rebuilds Compose apps.
- **1.8.1** · 2026-10-08 — **Tidier screens, safer domains.** Domains on their own line in the final box, a cleaner share screen, full progress notes, and a question before a Compose domain moves to a service that had none.
- **1.8.0** · 2026-10-08 — **Pick projects.** A list like Coolify's dashboard: pick a project and its apps, databases, services and domains move together. A review before every backup, `backup --project`, and a sharper look.
- **1.7.1** · 2026-10-07 — **A step-by-step guide.** A 4-step quick start and every screenshot retaken from a real move. Behind Coolify's proxy, the share screen names the other server instead of the proxy's address.
- **1.7.0** · 2026-10-06 — **All backups at once.** The ALL line deletes every backup in one go, or pick some. On the command line: `files delete --backups`.
- **1.6.0** · 2026-10-06 — **Saved files and disk space.** See and delete what the tool keeps on both servers. Enter picks the highlighted app, Recommended settings, and a built-in guide.
- **1.5.0** · 2026-10-06 — **Share codes and one command.** One short command per server. Checks against every Coolify update, and `coolify-mirror update`.
- **1.4.0** · 2026-10-06 — **Compose apps without a build.** Docker Compose apps start from the restored images, without cloning or building.
- **1.3.1** · 2026-10-06 — **Verified restores.** Success only when the new server really runs the apps. Build dependencies on the host travel too, and `--verify-redeploy` proves the next deploy.
- **1.2.0** · 2026-10-05 — **Pinned HTTPS and native dumps.** HTTPS-only transfer with a pinned certificate, native database dumps, a mandatory preflight, and Coolify's official transfer bundle inside.
- **1.1.0** · 2026-10-04 — **Domains last, open source.** A domains step at the end of every restore. Released under MIT with a one-line installer.
- **1.0.0** · 2026-10-01 — **First release.** Selective and full backups, sharing, restores with rollback, and the interactive menu.

---

## 🧩 Project layout

```
cmd/coolify-mirror     CLI + entry point
internal/ui            interactive menu (Bubble Tea, huh, lipgloss)
internal/engine        backup, share, fetch, selective/full restore, start, domains, saved files
internal/dbx           export + import planner for Coolify's database
internal/coolify       Coolify detection, psql, PHP runner, Laravel encryption
internal/archive       tar + zstd + age stream format
internal/transfer      share server + resumable download
lab/                   Docker lab with real Coolify servers
site/                  the website (static, Cloudflare Pages): coolify-mirror.pages.dev
```

Contributions and issues are welcome. **Not affiliated with Coolify / coolLabs** — “Coolify” is their trademark.

## 📄 License

[MIT](LICENSE)
