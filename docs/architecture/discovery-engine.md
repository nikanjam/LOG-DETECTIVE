# Discovery Engine

Status: proposed

## 1. Problem

Log paths cannot be hardcoded as the only source of truth. Nginx, Apache, mail stacks, databases, and hosting panels place logs according to effective configuration, includes, and virtual hosts. A default path such as `/var/log/nginx/access.log` is a hint. The agent must discover the path the service actually uses.

Discovery must also be extensible. Adding Exim or Redis support must not require rewriting the collector core.

## 2. Discovery contract

Every discovered source records:

| Field | Meaning |
|---|---|
| `source_id` | Stable ID derived from tenant, server, source type, and canonical identity |
| `source_type` | `file`, `journal`, `kmsg` |
| `service` | `nginx`, `php-fpm`, `kernel`, and similar |
| `path` or `journal_match` | File path or journal filter |
| `detection_method` | `config`, `systemd_unit`, `filesystem_hint`, `manual`, `panel` |
| `collection_status` | `active`, `paused`, `permission_denied`, `missing`, `error` |
| `last_success_at` | Last successful read |
| `cursor` | Byte offset plus file identity, or journal cursor, or kmsg sequence |
| `access_status` | `readable`, `denied`, `not_found` |
| `parser_type` | Hint for backend parsing, not a requirement that the agent fully parse |

`source_id` must survive agent restart. It must not change merely because a file rotated, because rotation changes file identity while the logical source stays the same.

## 3. Plugin model

```text
Discoverer interface
  Name()
  Detect(ctx, HostFacts) ([]Candidate, error)
```

The core engine:

1. Collects host facts once per cycle: distribution, init system, systemd availability, running units, listening hints only when already locally visible.
2. Runs registered discoverers with a timeout and error isolation. One broken discoverer must not stop the others.
3. Merges candidates, preferring config-derived paths over filesystem hints.
4. Applies operator allow, deny, and manual sources.
5. Emits a source inventory diff to the collector supervisor and to the backend.

New service support is a new discoverer plus optional parser hints. The tailer, buffer, and sender stay unchanged.

## 4. Host facts

Linux system discovery records:

- `/etc/os-release` identity
- whether PID 1 is systemd
- whether journald is usable by the agent user
- whether classic syslog files exist
- enabled and active units from systemd when accessible
- package or binary presence only as supporting evidence, never as the sole log path

Service presence without a readable log path becomes an inventory finding, not a fake source.

## 5. Nginx discovery

The Nginx discoverer must read effective configuration, not only the main file.

Required behavior:

1. Locate the Nginx binary or the running process config argument when visible.
2. Parse the main config and follow `include` directives, including globs.
3. Walk `http`, `server`, and relevant `location` contexts.
4. Extract `access_log` and `error_log`, including per-virtual-host paths.
5. Ignore `off` and syslog targets that are not local files, and record them as unsupported or delegated sources.
6. Resolve relative paths against the Nginx prefix.
7. Record the config file that produced each path.

Default paths are used only when config cannot be read, and the source is marked `filesystem_hint` with lower confidence.

Open question: some hosts deny the agent read access to Nginx config. The install guide must grant read access to config and logs without granting write access.

## 6. Apache discovery

The Apache discoverer follows the distribution-specific control file layout only as a starting point:

- Debian/Ubuntu: `apache2ctl -t -D DUMP_INCLUDES` is not used if it requires executing a binary with broad side effects. Prefer reading config files directly. If a helper command is ever added, it must be a fixed local inspection command, not a backend-supplied command.
- Extract `ErrorLog` and `CustomLog`, including virtual-host overrides and includes.
- Record per-vhost paths.

Until the parser is proven against real configs, Apache support stays behind Nginx in the implementation order.

## 7. Hosting panels

cPanel/WHM and DirectAdmin are separate discoverers.

Rules:

- Do not assume one directory layout for every panel version.
- Prefer panel-managed config and domain metadata when readable.
- Treat user home log paths as candidates that still need an access check.
- A panel discoverer may emit many sources. The collector supervisor must apply the same file limits and fairness rules.

Panel support is not in the agent MVP. The interface must exist so it can be added without core changes.

## 8. Other services

Planned discoverers, each independent:

| Service | Primary evidence | Notes |
|---|---|---|
| Exim | Exim config log paths | Hosting mail stacks often customize paths |
| Postfix | `postconf` values read from config files | Prefer config files over shelling out |
| Dovecot | Dovecot config `log_path` and related settings | |
| MySQL / MariaDB | `my.cnf` and includedir | Error log path varies by distribution |
| PostgreSQL | Not a file-only problem | `logging_collector` and `log_directory` matter |
| PHP-FPM | pool configs | `error_log`, `slowlog`, and catch-workers output |
| Redis | `redis.conf` `logfile` | Empty `logfile` means stdout or journal, not a missing file by default |
| Docker | container log driver | `json-file` paths under the Docker root; journald driver delegates to journal |
| systemd units | unit `StandardOutput` and journal match | Use journal collection rather than guessing a file |

Kubernetes is a later scope. The first design does not pretend a node agent can see every cluster log without runtime-specific access.

## 9. Manual sources

An operator can define a path such as:

```text
/home/example/app/storage/logs/laravel.log
```

Manual sources carry `detection_method=manual`, an optional parser hint, and the same checkpoint machinery as discovered files. Manual paths are validated as absolute paths. The agent refuses paths outside configured allow roots unless the operator explicitly expands the allow list. This limits accidental collection of unrelated sensitive files.

## 10. Rediscovery

Discovery reruns:

- on startup
- on a timer, initially every 60 seconds, configurable
- when watched config directories change
- when the backend publishes a new desired state

If a source disappears, the reader drains the open file if the inode is still readable, then marks the source `missing`. Checkpoints are retained for a grace period so a brief config rewrite does not reset offsets and duplicate the file.

## 11. Access status

Discovery and collection are separate. A discovered path that cannot be opened is reported as `permission_denied` with the path, owner, and mode when stat is allowed. The agent does not escalate privileges by itself.

## 12. Testing discovery

- Fixture configs with nested includes and globs.
- Virtual hosts with distinct log paths.
- `access_log off`.
- Relative paths.
- Unreadable config.
- Panel fixtures with non-default home layouts.
- A discoverer that panics or times out, proving isolation.
- Rediscovery after a path change, proving the old reader drains and the new path starts without losing the logical source record.
