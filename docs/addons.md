# Addon Management

## `addon list`

List installed addons.

```bash
shoehorn addon list
shoehorn addon list --output json
```

## `addon status`

View runtime status of an addon.

```bash
shoehorn addon status my-addon
```

From Shoehorn 0.8.0 it also shows the limits the addon runs with, and says so when addons are turned off for the whole install.

## `addon install` / `addon uninstall`

```bash
shoehorn addon install my-addon
shoehorn addon uninstall my-addon
```

From Shoehorn 0.8.0, uninstalling deletes the addon's secrets and the catalog entities it wrote. Installing it again and letting it sync writes the entities back. The CLI asks before it uninstalls; without a terminal, as in CI, pass `--yes`.

## `addon enable` / `addon disable`

Toggle without uninstalling.

```bash
shoehorn addon enable my-addon
shoehorn addon disable my-addon
```

From Shoehorn 0.8.0, `install`, `enable` and `config --set` fail with the reason when the addon doesn't load. The change is saved all the same: fix the cause and run `addon enable` again. `addon enable` also starts an addon Shoehorn switched off because its syncs kept crashing.

## `addon sync`

Run an addon's sync now instead of waiting for its schedule. Prints how it went, and fails when the sync fails.

```bash
shoehorn addon sync my-addon
```

A sync that takes longer than 20 seconds goes on without the CLI. See how it ended with `addon runs`. Needs Shoehorn 0.8.0 and a token with `marketplace:write`.

## `addon runs`

List an addon's last syncs, newest first. Shoehorn keeps the last 50.

```bash
shoehorn addon runs my-addon
shoehorn addon runs my-addon --limit 5 --output json
```

Needs Shoehorn 0.8.0 and a token with `marketplace:write`.

## `addon reload`

Load every enabled addon again. Use it when addons show status `not_loaded`
and you've fixed the cause.

From Shoehorn 0.8.0, enabled addons load on their own when the API starts. On
older versions, run this after an API restart or upgrade.

```bash
shoehorn addon reload
```

## `addon config`

View or update an addon's configuration from the command line instead of
the admin UI. With no flags, prints the current config. `--set` and
`--file` merge into the existing config rather than replacing it.

```bash
shoehorn addon config my-addon
shoehorn addon config my-addon --set api_url=https://api.example.com --set sync_mode=full
shoehorn addon config my-addon --file config.json
```

From Shoehorn 0.8.0, reading an addon's config needs the same as changing it: a token with `marketplace:write`. Secret fields can't go in config; the CLI tells you to use `addon secret set` for them.

## `addon secret`

Set, list, or delete an addon's secret values (API tokens, credentials).
Values are never returned once set -- only key names can be listed.

```bash
shoehorn addon secret set my-addon api_token s3cr3t
shoehorn addon secret list my-addon
shoehorn addon secret delete my-addon api_token
```

From Shoehorn 0.8.0, the addon has to be installed, and `secret set` takes only a key the addon's manifest declares as a secret field. Any other key is refused with the list of secrets it does declare.

Secrets need a token with `marketplace:write`, like config. Tokens with only `admin:write` still work for now; that route goes in Shoehorn 1.0.

## `addon logs`

View recent logs for an addon. From Shoehorn 0.8.0 this needs a token with `marketplace:write`.

```bash
shoehorn addon logs my-addon
shoehorn addon logs my-addon --limit 50
```

## `addon browse`

Browse the addon marketplace.

```bash
shoehorn addon browse
```

## `addon publish`

Publish an addon to the marketplace. `manifest.json` and `dist/addon.js` go up in one request, and your tenant's installation loads the new version straight away.

```bash
shoehorn addon publish --dir ./my-addon
```

When a new version asks for permissions the published one doesn't have, such as `entities:write`, a URL it wants to call, or a method on one, the CLI lists them and asks before it publishes. A URL whose entry lists methods shows them after it, separated by spaces: `https://api.example.com/* GET POST`. Without a terminal, as in CI, the publish stops and names them. Accept them with `--accept-permissions`, separated by commas and written as the CLI showed them:

```bash
shoehorn addon publish --accept-permissions 'entities:write,https://api.example.com/* GET POST'
```

Keep that list in your pipeline: a later version that asks for more fails there until someone adds the new permission to it.

If the manifest asks for higher limits than this Shoehorn allows, the addon is published and runs with the lower ones. The CLI lists them.

The SDK preview doesn't load addon UI. If there's a `dist/frontend.js`, the CLI doesn't upload it and says so.

Against a Shoehorn API older than 0.8.0, the CLI publishes the manifest and the code in two steps, `dist/frontend.js` included, as it did before.

From Shoehorn 0.8.0, publishing needs the `marketplace:admin` scope. Addon code runs inside the Shoehorn API, so `marketplace:write` installs and configures addons but no longer publishes them. A personal access token can carry `marketplace:admin` if you hold the `marketplace:admin` or `tenant:admin` role, and it stops publishing as soon as you lose that role.

## `addon init` / `addon build` / `addon dev`

Scaffold, build, and develop addons locally.

```bash
shoehorn addon init my-addon
shoehorn addon build
shoehorn addon build --dir ./addons/my-addon
shoehorn addon dev
```
