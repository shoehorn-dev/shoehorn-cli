# Addon Management

## `addon list`

List installed addons. From Shoehorn 0.8.0 the Last sync column says how each addon's last sync ended, such as `ok, 42 items` or `failed (threw, UPSTREAM)`.

```bash
shoehorn addon list
shoehorn addon list --output json
```

## `addon status`

View the status of an addon.

```bash
shoehorn addon status my-addon
shoehorn addon status my-addon -o json
```

From Shoehorn 0.8.0 the status is the stored one, in the words `addon list` uses: `running`, `error`, `stopped`, `switched_off` or `loading`. It also shows the addon's name, version and schedule, how the last sync ended (`ok, 42 items` or `failed (threw, UPSTREAM)`), the limits the addon runs with, and says so when addons are turned off for the whole install. For an addon that takes webhooks from GitHub, GitLab, Stripe or another service that signs them, it shows the address to give that service. `-o json` gives all of it in one document.

The command fails for an addon that isn't installed.

## `addon install` / `addon uninstall`

```bash
shoehorn addon install my-addon
shoehorn addon uninstall my-addon
```

From Shoehorn 0.8.0, `addon install` lists what the addon may do, such as the hosts it can call, and asks before it installs. `--yes` skips the question. Without a terminal, as in CI, it prints the list and installs.

From Shoehorn 0.8.0, uninstalling deletes the addon's secrets and the catalog entities and documents it wrote. Installing it again and letting it sync writes them back. The CLI asks before it uninstalls; without a terminal, as in CI, pass `--yes`.

## `addon enable` / `addon disable`

Toggle without uninstalling.

```bash
shoehorn addon enable my-addon
shoehorn addon disable my-addon
```

From Shoehorn 0.8.0, `install`, `enable` and `config --set` fail with the reason when the addon doesn't load. The change is saved all the same: fix the cause and run `addon enable` again. `addon enable` also starts an addon Shoehorn switched off because its syncs kept crashing.

## `addon sync`

Run an addon's sync now instead of waiting for its schedule. Prints how it went, and fails when the sync fails. A sync that takes longer than 20 seconds is waited for, up to 45 seconds more, also while Shoehorn restarts or can't be reached for a moment. If the sync has no outcome by then, the command fails, names the run and tells you to look at `addon runs`. That is a sync that is still going, or one that was running when Shoehorn crashed. A sync that a reload, a disable or a normal restart stopped is in `addon runs` as failed.

```bash
shoehorn addon sync my-addon
```

Needs Shoehorn 0.8.0 and a token with `marketplace:write`.

## `addon runs`

List an addon's last syncs, newest first. Shoehorn keeps the last 50. A sync that runs now is in the list as `running`. The Reason column says how a failed one failed. `threw`, `timed_out` and `crashed` are the addon's own failures; when its code let a Shoehorn error through, the kind is there too, as in `threw, UPSTREAM`. `reported` is a failure the addon returned itself, its own or the other system's. The others aren't the addon's doing: `stopped` (a restart, a disable or a reload cut it off), `lost` (Shoehorn went down while it ran, or couldn't save how it ended), `no_room` (it got no room to run in time) and `internal` (Shoehorn couldn't run it).

```bash
shoehorn addon runs my-addon
shoehorn addon runs my-addon --limit 5 --output json
```

Needs Shoehorn 0.8.0. A token with `marketplace:read` gets the runs without the error text and the message; `marketplace:write` gets all of it.

## `addon changes`

List who published, installed, configured, enabled, disabled, uninstalled, retired or restored an addon, and who set or deleted its secrets, newest first. A config change names the settings and not their values. An uninstalled addon keeps its list, and it works for widgets and templates too.

```bash
shoehorn addon changes my-addon
shoehorn addon changes my-addon --limit 100 --output json
```

Needs Shoehorn 0.8.0 and a token with `marketplace:write`.

## `addon read`

Ask an installed addon a question and print the answer as JSON. The addon names the questions it answers, its reads, in its manifest. Without a read, the command lists the ones there are and their parameters.

```bash
shoehorn addon read my-addon
shoehorn addon read my-addon open-issues --param project=PAY
shoehorn addon read my-addon open-issues --param project=PAY | jq '.[].key'
```

The addon runs to answer, with its own credentials, and it can't change anything in Shoehorn meanwhile. An answer is at most 64 KB. What an answer can hold is up to the addon, and it can be more than you could see in the system it reads from. The audit log records who asked what, without the parameters' values.

Needs Shoehorn 0.8.0. Asking takes the `marketplace:user` role or one that manages addons; an API key needs `marketplace:call` or `marketplace:write`, and `marketplace:read` to list the reads.

## `addon reload`

Load every enabled addon again. Use it when addons show status `not_loaded`
and you've fixed the cause.

From Shoehorn 0.8.0, enabled addons load on their own when the API starts. On
older versions, run this after an API restart or upgrade.

```bash
shoehorn addon reload
```

The command fails when an addon didn't load, and names it.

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
shoehorn addon secret set my-addon api_token      # asks for the value, typed unseen
shoehorn addon secret list my-addon
shoehorn addon secret delete my-addon api_token
```

In a script, pipe the value in or read it from a file:

```bash
printf '%s' "$API_TOKEN" | shoehorn addon secret set my-addon api_token
shoehorn addon secret set my-addon api_token < token.txt
```

The line ending at the end of the input is dropped, and an empty value is refused. A value can still be the last argument (`secret set my-addon api_token s3cr3t`), but then it stays in your shell history and other users of the machine can see it while the command runs. A lone `-` as the value means standard input.

From Shoehorn 0.8.0, the addon has to be installed, and `secret set` takes only a key the addon's manifest declares as a secret field. Any other key is refused with the list of secrets it does declare. A secret that checks a service's webhooks takes at least 16 characters.

Secrets need a token with `marketplace:write`, like config. Tokens with only `admin:write` still work for now; that route goes in Shoehorn 1.0.

## `addon logs`

Show the newest lines an addon logged, oldest first. From Shoehorn 0.8.0 this needs a token with `marketplace:write`.

```bash
shoehorn addon logs my-addon
shoehorn addon logs my-addon --limit 20
```

From Shoehorn 0.8.0 a line's fields follow its message, as JSON. `-o json` has them under `fields`. It also says where a line came from: `runId` for a line a sync wrote, which is the `id` of that run in `shoehorn addon runs -o json`, and `requestId` for a line a route or webhook call wrote.

An addon that isn't loaded has no log: it isn't installed, is disabled, or didn't load. From Shoehorn 0.8.0 the command fails for one and points you to `shoehorn addon status`, which says why.

The API pod that answers keeps the last 100 lines of each addon, and loses them when it restarts. `--limit` shows fewer. For what a sync said and how it ended, `shoehorn addon runs` has the last 50 runs, and those survive a restart.

## `addon browse`

Browse the addon marketplace. Lists every addon, also when the marketplace has more than one page of them.

```bash
shoehorn addon browse
shoehorn addon browse --retired
```

`--retired` lists the addons that were taken out of the marketplace instead. It needs Shoehorn 0.8.0 and a token with `marketplace:admin`.

## `addon retire` / `addon restore`

Take an addon out of the marketplace, and bring it back.

```bash
shoehorn addon retire my-addon
shoehorn addon restore my-addon
```

Nobody can install a retired addon. Where it's installed it keeps running, and you can still publish fixes to it: it stays retired. Its slug stays taken.

Needs Shoehorn 0.8.0 and a token with `marketplace:admin`.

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

A first publish doesn't ask. It installs the addon and lists what the addon may do.

If the manifest asks for higher limits than this Shoehorn allows, the addon is published and runs with the lower ones. The CLI lists them.

The version is stored also when its code then doesn't load. The command prints why and fails, and a pipeline stops there. `-o json` prints the answer as JSON.

The SDK preview doesn't load addon UI. If there's a `dist/frontend.js`, the CLI doesn't upload it and says so.

Against a Shoehorn API older than 0.8.0, the CLI publishes the manifest and the code in two steps, `dist/frontend.js` included, as it did before.

From Shoehorn 0.8.0, publishing needs the `marketplace:admin` scope. Addon code runs inside the Shoehorn API, so `marketplace:write` installs and configures addons but no longer publishes them. A personal access token can carry `marketplace:admin` if you hold the `marketplace:admin` or `tenant:admin` role, and it stops publishing as soon as you lose that role.

From Shoehorn 0.8.0 a publish is refused when the manifest has a field Shoehorn doesn't know, or one that does nothing. The CLI prints every problem on its own line:

```
manifest.json has 2 problems:
  - addon.permisions isn't a manifest field. Did you mean addon.permissions?
  - addon.routes does nothing: handleRoute gets every request under the addon's URL. Remove it
```

## `addon validate`

Check an addon as publishing would, without publishing it. Nothing is stored and nothing is loaded.

```bash
shoehorn addon validate
shoehorn addon validate --dir ./my-addon
```

It sends `manifest.json`, and `dist/addon.js` if it's built, and prints what publishing would answer: the manifest's problems, the permissions a new version adds, and the limits this Shoehorn lowers.

```
Ready to publish: "my-addon" 0.2.0 would replace the published version.
Publishing asks you to accept these permissions:
  - entities:write
In a pipeline, publish with --accept-permissions 'entities:write'.
Nothing was stored.
```

It exits 1 when publishing would be refused, so you can run it in a pipeline before the publish step. Before the code is built it checks the manifest alone, and tells you when the addon has no code anywhere yet.

It needs Shoehorn 0.8.0 and the `marketplace:admin` scope, as publishing does. An older Shoehorn can't check an addon without publishing it, and the CLI says so and sends nothing else.

## `addon init` / `addon build` / `addon dev`

Start, build and develop addons locally.

```bash
shoehorn addon init my-addon
shoehorn addon build
shoehorn addon build --dir ./addons/my-addon
shoehorn addon dev
```

`addon init` makes a project that installs, type-checks, tests and builds as it is: `manifest.json`, `src/index.ts` with one route and a sync, `src/index.test.ts` on the SDK's mock, the esbuild and TypeScript setup, and `AGENTS.md` with a `CLAUDE.md` that imports it, for coding assistants. The type check leaves out the DOM and Node, so an API the sandbox lacks is a type error. `--tier declarative` makes a manifest and no code. `--sdk <folder or tarball>` installs the SDK from there instead of npm, for work on the SDK itself.

`addon dev` runs the project's `npm run dev` and rebuilds the bundle on every change until you stop it with Ctrl+C or a termination signal. A dev script that is still running five seconds after that is killed. Nothing is sent to Shoehorn. A build that fails removes the bundle, so you can't publish the one from before the mistake. If the script ends by itself, the command says so and fails: a project made by an older `addon init` has a dev script that builds once and stops.
