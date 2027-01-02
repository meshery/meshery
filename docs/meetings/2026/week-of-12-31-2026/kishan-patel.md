# Hi, I'm Kishan Patel!

I'm a CS undergrad at Dr. MCET (Coimbatore, India) focused on backend and systems engineering. I first came across Meshery through [CLOTributor](https://clotributor.dev), and I've been hooked on contributing here ever since.

Across Meshery, I've had 18 PRs merged (14 in `meshery/meshery`, 4 in `meshery-extensions/meshery-mcp-server`). A few with the clearest before-and-after impact:

- **`mesheryctl design analyze` (#27540):** Before, pre-deploy security rules (`SEC-RBAC-001`, `SEC-NET-001`) couldn't be run offline from the CLI. After, users can run local offline analysis directly without needing a running server.
- **Safer filter deletion (#26155):** Before, `filter delete <name-prefix>` iterated a map in random order and could delete an arbitrary filter. After, ambiguous prefixes and duplicate exact names fail explicitly with matching IDs.
- **Lossless `design deploy` (#27326):** Before, `metadata.dependsOn`, custom fields, and 64-bit integers were silently dropped during deploy. After, YAML/JSON decoding preserves them intact.
- **Server reliability, security, and bounds (#26047, #26312, #26347, #26412):** Fixed JWT verification failures on valid base64url payloads (`-`/`_`), sanitized registry `order`/`sort` inputs, returned HTTP 500 on datastore failures, capped pagination offsets, eliminated a `K8sContext` data race and nil-helper panic in `RegisterAction`, and guarded `changeOperatorStatus` against unknown/empty `ctxID`.
- **`meshery-mcp-server` (meshery-extensions/meshery-mcp-server#169, meshery-extensions/meshery-mcp-server#170):** Added bounded retries with overflow-safe `Retry-After` capping and typed errors for `429`/`503` responses (hardening `Ping`), and implemented `get_component`.

Currently, I'm focusing heavily on `mesheryctl` and the MCP server, working on open follow-ups `design analyze --evaluate` (#27930) and plaintext HTTP warnings and HTTPS redirect downgrade blocking in `mesheryctl` (#28107), with plans to apply for LFX Mentorship.

Outside of open source, I worked as an AI evaluator and contract software engineer at Shipd by Datacurve, where I used to build Dockerized coding environments and automated tests in Go and Python to benchmark AI coding agents. Working across so many different repositories gave me a strong habit of navigating unfamiliar code fast and writing thorough tests. I want to bring that exact approach to Meshery to tackle complex issues and make meaningful, reliable contributions.

Beyond coding, I love writing and blogging to share my engineering experiences and knowledge with others. I also enjoy reviewing other contributors' work, even though the maintainers here already review PRs impressively fast! Since I love interacting with people and thrive in leadership roles, I would also love to grow into a community manager role down the road.

Looking forward to learning from everyone, shipping solid fixes, and sticking around for the long haul.

- **GitHub:** [@kishanpatelp1](https://github.com/kishanpatelp1)
- **LinkedIn:** https://www.linkedin.com/in/kishanpatelp1/
