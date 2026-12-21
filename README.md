<h1>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/logo/mars-horizontal-dark.svg">
    <img alt="mars" src="assets/logo/mars-horizontal.svg" height="64">
  </picture>
</h1>

Interactive CLI for opening AWS Systems Manager sessions without remembering the
full `aws ssm start-session` syntax.

## Requirements

- AWS CLI v2
- Session Manager Plugin
- At least one configured AWS profile
- Permissions for EC2 and SSM discovery and sessions

The AWS CLI is used for two things only: starting sessions
(`aws ssm start-session`, so `--dry-run` prints a command you can copy) and
interactive SSO login (`aws sso login`). Profiles, regions, instances, and
remote-host discovery use the AWS SDK for Go v2 directly, reading the same
`~/.aws/config` and `~/.aws/credentials`. When an SSO session has expired, the
tool runs `aws sso login` once and retries.

Optional remote-host discovery uses read permissions for RDS, DocumentDB,
ElastiCache, Amazon MQ, and EC2 subnets. A missing permission only hides that
service and prints a warning; the remaining sources still work.

## Build and run

```sh
go build -o mars ./cmd/mars
./mars
```

To print the embedded version:

```sh
./mars --version
```

```text
  ▄▄▄ ▟█▙
▗████▙▝▀▘   mars
████████    versión dev
▝▀████▀▘
```

Unreleased local builds report `dev`. Stable release binaries are published
from merged pull requests to `main` and are available from the repository's
GitHub Releases page.

## Terminal UI

Interactive terminals use a drill-down view stack: profile, optional region,
instances, action overlay, and remote-resource scan. AWS requests run in the
background and the UI remains responsive.

When the configuration contains bookmarks, the TUI opens on a home view that
lists them below an "Explorar perfiles AWS…" entry. `Enter` on a bookmark
starts it; a bookmark with `tunnels` starts every tunnel in parallel and each
one appears in the sessions panel as `bookmark/tunnel`. `Enter` on the explore
entry opens the profile selector, and `Esc` there returns to the home view.
Without bookmarks the TUI opens directly on the profile selector.

Every screen shares the same minimal layout: a header with the current path
(`mars › profile › region`) and list metadata, the view's content, the
sessions panel (only while sessions are running), a status line and a footer
with the shortcuts available in that context. Shortcuts are lowercase:

- `j`/`k` or up/down moves the current selection; `Enter` selects
- `/` starts fuzzy filtering; global shortcuts are ignored while typing a filter
- `Esc` clears an applied filter, otherwise returns to the previous view (the
  base view never exits on `Esc`)
- In the instance list: `Enter` opens the action menu, `s` starts a shell,
  `p` opens direct port forwarding, `h` scans remote hosts, `g` changes the
  region and `Ctrl+R` bypasses the cache and refreshes the inventory
- The action menu accepts `s`, `p` and `h` directly as well
- `Tab` moves the focus between the list and the sessions panel; with the
  panel focused, `x` stops the selected session, `b` saves it as a bookmark and
  `Esc` returns to the list
- `?` toggles the full help
- `q` exits; with active sessions it asks for confirmation first, because
  exiting closes them. A second `Ctrl+C` forces the exit

The theme follows the terminal's light/dark background and detected color
profile, degrading from TrueColor to ANSI. Color is used sparingly (an accent
for focus and the current location, green/red/yellow only for status glyphs)
and never as the only signal: the selected row is marked with `›`, and state is
shown with `●`/`○` and `✓`/`✗`. `NO_COLOR`, `--no-color`, and `TERM=dumb`
produce an unstyled text fallback that keeps those glyphs. Only dialogs have a
border. The minimum supported size is `80x24`.
When stdin or stdout is redirected, the CLI automatically falls back to numbered
prompts so ANSI control sequences never leak into pipelines. Use `--plain` to
request that mode explicitly.

Select an AWS profile, enabled region, and running EC2 instance online in SSM,
then start one of:

1. Interactive terminal
2. Port forwarding to the selected instance
3. Port forwarding through the instance to a remote host

Instances can be filtered by Name tag, instance ID, or private IP.

To keep a session for later, show the sessions panel, select it, and press `b`.
The dialog suggests a name (`<instance>-<type>-<local port>`), rejects names
that are already taken, and appends the bookmark to the configuration file. It
then appears in the home view.

## Remote-host discovery

Remote-host forwarding combines three sources in a single selector:

- Resources discovered in the EC2 instance's VPC: RDS/Aurora instances and
  clusters, DocumentDB, ElastiCache, and Amazon MQ protocol and web-console
  endpoints
- Manually configured `targets` that match the current profile and region,
  listed after the discovered resources with the type `configurado`
- An arbitrary host and port entered interactively ("Otro host…", the last
  entry); an empty local port reuses the remote port

The discovered endpoint or target supplies its remote port; only the local port
is asked.
VPC filtering reduces irrelevant results but does not validate security groups,
DNS, routes, or actual network connectivity.

RabbitMQ web-console bookmarks use the traditional TLS management listener on
remote port `15671`. AMQPS continues to use the endpoint reported by AWS,
normally `5671`.

## Configuration and bookmarks

See `config.example.yaml` for the complete format. The default location is:

- macOS: `~/Library/Application Support/mars/config.yaml`
- Linux: `~/.config/mars/config.yaml`

Use `--config path/to/config.yaml` to load another file. When the TUI saves a
bookmark it creates the file and its parent directory if needed, writes it
atomically with mode `0600`, and only appends the new entry to the `bookmarks`
list: comments, blank lines, and every other setting are kept as they were.

Targets with an empty `profile` or `region` apply to every profile or region.
Bookmarks support `shell`, `port-forward`, and `remote-host` session types.
They may also contain a `tunnels` list; every entry is started concurrently
through the bookmark's instance and grouped under its name in the sessions
panel. See `config.example.yaml` for the format.

Use `--dry-run` to print (plain mode) or preview (TUI) the exact shell-safe AWS
CLI command without starting a session. This also previews every command in a
multi-tunnel bookmark; the TUI lists them one per line in the status area.

Instance and remote-resource responses are cached under the user's cache
directory. Set the lifetime with `--cache-ttl` (default `5m`) and use `Ctrl+R`
for a manual refresh.

## IAM read permissions

The exact policy can be narrowed to your environment. Discovery may call:

- `ec2:DescribeRegions`, `ec2:DescribeInstances`, `ec2:DescribeSubnets`
- `ssm:DescribeInstanceInformation`, `ssm:StartSession`
- `rds:DescribeDBInstances`, `rds:DescribeDBClusters`,
  `rds:DescribeDBSubnetGroups`
- `docdb:DescribeDBInstances`, `docdb:DescribeDBClusters`,
  `docdb:DescribeDBSubnetGroups`
- `elasticache:DescribeCacheClusters`, `elasticache:DescribeCacheSubnetGroups`
- `mq:ListBrokers`, `mq:DescribeBroker`

## Development

Create a development branch from `dev` or `main`, then run the test suite
before opening a pull request:

```sh
go test ./...
```

Pull requests should explain the user-visible change, include tests for new
behavior where practical, and keep unrelated refactors out of the same
change. See [CONTRIBUTING.md](CONTRIBUTING.md) for the complete workflow.

## License

mars is distributed under the GNU General Public License, version 3 or
later. See [LICENSE](LICENSE).
