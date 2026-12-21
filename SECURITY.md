# Security policy

This page is for anyone who finds a vulnerability in Kourou. The docs site publishes the same policy in [vulnerability reports and advisories](https://kourou.neblens.com/operate/security/vulnerability-reports/). The boundaries Kourou is designed to keep are described in the [security model](contributing/architecture/security.md).

## Supported versions

- Only the latest stable release and `main` receive security fixes.
- A fix ships as a new patch release of the latest stable line, never as a moved tag.
- Release candidates and older lines receive none, and there is no long-term support line.

## Reporting a vulnerability

Please report vulnerabilities privately through [GitHub private vulnerability reporting](https://github.com/neblens/kourou/security/advisories/new), never in a public issue, and keep the report private until a fix ships.

A useful report says what an attacker can do, the version or commit affected, and the steps to reproduce it.

- You get an acknowledgment within 5 business days.
- You get a first assessment within 10 business days: whether the report is accepted, and its severity if it is.
- For an accepted vulnerability, the target is a fixed release and a published advisory within 90 days of the report.

## Security advisories

Each accepted vulnerability gets a [security advisory](https://github.com/neblens/kourou/security/advisories) with a CVE ID, naming the affected versions and the release that fixes it. The advisory is published together with that release, whose notes link to it.
