---
title: Security model
description: What Kourou assumes about the threats around your models, devices and install, and the boundaries it keeps against each.
sidebar:
  order: 1
---

Kourou holds trained models, often a company's most valuable intellectual property, and hands them to devices in the field.
Its design assumes that:

- uploaded files may be hostile;
- the public network is hostile, and devices get stolen;
- any one process could one day be compromised;
- a recorded signature or handshake could be attacked years later by a quantum computer.

## Boundaries

| Boundary                                                            | Threat it answers                                                |
| ------------------------------------------------------------------- | ---------------------------------------------------------------- |
| [Hostile uploads](/operate/security/hostile-uploads/)               | A model file that runs code when opened                          |
| [Organization isolation](/operate/security/organization-isolation/) | One organization reading or probing another's models             |
| [Signed links](/operate/security/signed-links/)                     | A stolen device exposing more than one build                     |
| [Admin access](/operate/security/admin-access/)                     | Someone without an operator certificate managing the install     |
| [Process separation](/operate/security/process-separation/)         | A compromised process reaching what it does not need             |
| [Keys and secrets](/operate/security/keys-and-secrets/)             | A database, backup or bucket leak yielding usable keys or builds |
| [Webhooks](/operate/security/webhooks/)                             | A webhook URL pointing at your internal network                  |
| [Rate limits](/operate/security/rate-limits/)                       | A flood of requests reaching the database                        |
| [Browser uploads](/operate/security/browser-uploads/)               | A web page on another domain reaching more than upload chunks    |

## Reporting a vulnerability

Report a vulnerability privately, as [vulnerability reports and advisories](/operate/security/vulnerability-reports/) describes, never in a public issue.

## Next steps

- [Process separation](/operate/security/process-separation/): what each process holds.
- [Component inventory](/operate/security/component-inventory/): the components of the release you run, and the scan that blocks a release with a critical vulnerability.
- [Requirements](/operate/guides/custom-deployment/requirements/#network): which process faces which network.
