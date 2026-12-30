# Configuration

## Config File

Location: `~/.shoehorn/config.yaml`, or the path in `SHOEHORN_CONFIG` or `--config`.

```yaml
version: "1.0"
current_profile: default

profiles:
  default:
    name: Default
    server: http://localhost:8080
    auth:
      provider_type: pat
      access_token: shp_xxxxxxxxxxxx
      user:
        email: jane@example.com
        name: Jane Smith
        tenant_id: acme-corp

  prod:
    name: Production
    server: https://api.shoehorn.dev
    auth:
      provider_type: pat
      access_token: shp_prod_xxxx
      user:
        email: jane@example.com
        tenant_id: acme-corp
```

## Multiple Profiles

```bash
# Login to each environment
shoehorn --profile prod auth login --server https://api.shoehorn.dev --token shp_prod_xxx
shoehorn --profile staging auth login --server https://staging.shoehorn.dev --token shp_stg_xxx

# Use a specific profile for any command. Without --profile, commands use
# current_profile from the config file, which --profile never changes.
# To change the default, edit current_profile in the config file.
shoehorn --profile prod get entities
shoehorn --profile staging forge molds list
```

## Global Flags

All commands accept these flags:

| Flag | Short | Default | Description |
|------|-------|---------|-------------|
| `--output` | `-o` | (interactive) | Output format: `json`, `yaml`, or `table` |
| `--no-interactive` | `-I` | `false` | Disable TUI, force plain text output |
| `--interactive` | `-i` | `false` | Force interactive TUI mode |
| `--debug` | | `false` | Enable debug logging to stderr |
| `--profile` | | the config file's `current_profile` | Profile to use for this command. It doesn't change `current_profile` |
| `--config` | | `~/.shoehorn/config.yaml` | Config file path. `SHOEHORN_CONFIG` sets it too, and the flag wins over the variable |

Debug logging can also be enabled with `SHOEHORN_DEBUG=1`.

## Credentials from the Environment

In a pipeline, set these instead of signing in. No config file is needed:

| Variable | Description |
|----------|-------------|
| `SHOEHORN_SERVER` | The Shoehorn to use |
| `SHOEHORN_TOKEN` | The token |
| `SHOEHORN_TOKEN_FILE` | A file that holds the token, instead of `SHOEHORN_TOKEN` |

A token without `SHOEHORN_SERVER` is only used by `auth login`, and `SHOEHORN_SERVER` without a token is an error. `--profile` and `--config` go before the variables.

## Script-Friendly Output

Any command can be piped to `jq` or used in scripts:

```bash
shoehorn get entities --output json | jq '.[] | select(.type == "service") | .name'
shoehorn get team platform-team --output json | jq '.members[].email'
shoehorn whoami --output json | jq '.tenant_id'
```

## Shell Completion

Generate completion scripts for your shell.

```bash
# Bash
shoehorn completion bash > /etc/bash_completion.d/shoehorn

# Zsh
shoehorn completion zsh > "${fpath[1]}/_shoehorn"

# Fish
shoehorn completion fish > ~/.config/fish/completions/shoehorn.fish

# PowerShell
shoehorn completion powershell > shoehorn.ps1
```

## Interactive TUI Controls

All table views share the same key bindings:

| Key | Action |
|-----|--------|
| `j` / `↓` | Move down |
| `k` / `↑` | Move up |
| `Enter` | Select item / expand details |
| `q` / `Esc` | Quit / clear filter |
| `Backspace` | Remove last filter character |
