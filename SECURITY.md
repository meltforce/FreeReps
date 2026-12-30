# Security policy

## Reporting a vulnerability

Please report vulnerabilities privately through
[GitHub's reporting form](https://github.com/meltforce/FreeReps/security/advisories/new),
not in a public issue, pull request or discussion.

This covers the server, the web dashboard, the MCP server and the iOS app.

A useful report contains:

- the affected version or commit
- how the server is reached and authenticated (Tailscale, application login, or
  neither)
- the steps to reproduce
- the impact you see

Please use demo or made-up data, and leave real health data, tokens and
passwords out of the report.

## Supported versions

Fixes go into `main` and the next release. Older releases get no backports, so
please check that the problem still exists in the
[latest release](https://github.com/meltforce/FreeReps/releases/latest).
