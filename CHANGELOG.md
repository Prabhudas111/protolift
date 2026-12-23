# Changelog

## v0.2.0 (2026-12-23)

Easier setup.

- **Three steps to start:** install, log in to your cloud, `protolift up`. The first `up` asks once and sets up
  the cloud account itself, so `protolift init` is no longer a required step (it still works, for admins).
- **Settings in one line:** `protolift config size=M idle_minutes=60`, or `protolift config run="npm run dev" ports=3000`
  for a folder without a compose file. No file to find or edit. `protolift config` alone shows the settings.
- **Short settings file:** only what you chose is written. Defaults are left out.
- **`--name` envs start from the folder's settings** instead of an empty file, and `config --name x` changes only that env.

## v0.1.0 (2026-11-05)

First release.

- **Clouds as plug-ins:** AWS and Google Cloud (`--cloud aws|gcp`). Each cloud is one adapter, and Azure is planned.
- **Cost control:** daily and monthly budgets per project and in total (`protolift budget`), `protolift cost`,
  `up` refuses over budget, and the box stops itself when its budget runs out, even with the laptop closed.
- **AI agents:** MCP server over stdio and local HTTP (`protolift mcp`), an Agent Skill, and `--json` output.
- **Local control screen:** `protolift ui`, loopback only, token-protected.
- No outside code contributions: outside pull requests are closed automatically.

- `init`, `up`, `status`, `list`, `stop`, `resize`, `down`, `uninstall`, `config`, `ssh`, `logs`.
- Boxes in your own AWS account, with no inbound rules: access goes through AWS Systems Manager with 60-second SSH keys.
- Two-way live file sync (a pinned, checksum-verified Mutagen with a private daemon).
- Every published port mirrored to the same port on `localhost`, with automatic reconnects.
- Chip chosen from your images (ARM when every image supports it). Size suggested from your stack, with the price shown first.
- Three-layer idle stop: a box timer, a 12-hour cap, and a CloudWatch alarm.
- `.env` files copied laptop → box only, owner-only, never printed.
- Several folders on one box via a settings file kept outside your repo.
- macOS, Linux and Windows on Intel and ARM.

Measured on Google Cloud (asia-south1, n2-standard-2): first `up` 278 s, wake 41 s, a saved change visible
on `localhost` through IAP in 0.22 s (median of 10).

Measured on AWS, on a fresh box: first `up` in 93 s, later `up` in 15 s, waking a stopped box in 27 s,
and a saved change visible on `localhost` in 0.22 s (median of 10).
