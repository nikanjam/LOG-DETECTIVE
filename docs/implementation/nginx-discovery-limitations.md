# Nginx Discovery Limitations

The Agent does not implement the full Nginx configuration language.

## Discovery method

1. If a fixed binary exists at `/usr/sbin/nginx`, `/usr/bin/nginx`, or `/usr/local/nginx/sbin/nginx`, the Agent may run `nginx -T` with a timeout and an output limit.
2. The command uses a fixed argument list. It does not interpolate backend-supplied strings and does not invoke a shell.
3. If `nginx -T` is unavailable or fails, the Agent parses the configured `nginx.conf` directly.

`nginx -T` was not executed in this environment because no Nginx binary was installed.

## Supported subset

- comments
- single-quoted and double-quoted values
- escaped characters outside single quotes
- nested blocks
- `include` with globs, duplicate includes, and circular includes
- relative include paths resolved against the main config directory, used as prefix
- `access_log` and `error_log`
- `access_log off`
- `error_log stderr` recorded as unsupported
- `syslog:` recorded as unsupported
- variable paths recorded as unsupported
- multiple log destinations
- simple context inheritance: a child context inherits parent logs until it sets its own

## Not claimed

- full `if`, `map`, `geo`, or `include` evaluation identical to Nginx
- variable expansion
- `nginx -T` as a mandatory dependency
- automatic following of logs outside configured allow roots

Relative log paths are resolved against the main configuration directory. A host whose compiled prefix differs from that directory can produce a wrong relative path. Prefer absolute log paths.

Missing includes and permission errors are reported as unsupported discovery results. They do not become healthy file sources.
