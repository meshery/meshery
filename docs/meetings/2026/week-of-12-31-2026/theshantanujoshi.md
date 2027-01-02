Hello, Meshery Community!

I'm Shantanu Joshi (@theshantanujoshi), a student at IIT Jodhpur's School of AI and Data Science with an interest in software engineering, open source, infrastructure, and developer tooling.

I'm relatively new to the Meshery community, and I've been getting familiar with the project by testing its integrations, reading implementation code, reviewing pull requests, and improving the accuracy of contributor-facing documentation. My first contributions have focused on the Meshery MCP Server, where I've learned more about Go testing practices, Meshery's registry APIs, and how MCP tools connect to Meshery Server.
My contributions so far:

1. My first merged PR: integration coverage for search_components
meshery-mcp-server #163 — Cover search_components against a live Meshery server · Merged

I added a build-tagged Go integration test for the search_components tool. The test searches for components with kind: Deployment and model: kubernetes, requires a non-empty result, and verifies that every returned component satisfies both filters.

I also tested the integration against my local Meshery v1.0.88 instance. This contribution helped me understand the project's integration-test harness, registry search behavior, and the importance of checking not only whether a tool returns data, but whether the returned data matches its contract.
2. Installation, integration, and documentation review
Review of meshery-mcp-server #73 · Review submitted

I compared the installation and integration guides with the current CLI implementation, tool registration code, and documentation requirements. My feedback covered:
- Updating outdated tool availability information, including the status of search_components and list_relationships.
- Correcting startup and installation-verification instructions to match the actual CLI behavior.
- Clarifying authentication requirements and pointing contributor instructions to the real tool-registration functions.
- Adding practical input/output examples so users can understand how to invoke working registry tools.
- Reproducing a Go formatting issue locally and identifying the relevant gofmt fix.
This review reinforced how important it is for documentation to match the code people can actually run.
3. API client and tool-contract review
Review of meshery-mcp-server #161 · Review submitted

I ran focused Go tests for the Meshery client, MCP tools, and MCP server packages while reviewing new list_designs, list_environments, and list_connections functionality.

I identified a mismatch in the list_environments contract: its MCP input described the organization ID as optional even though the Meshery Server endpoint requires it. This was a useful lesson in checking tool schemas against upstream API requirements, not just relying on passing unit tests.
Community milestones
I've earned my Certified Meshery Contributor certificate and Meshery contributor badges. I'm grateful to the community for the opportunity to learn through real issues, code reviews, and contributions.
What I'm working on next
I'm discussing a focused documentation contribution to docs/tools-reference.md, adding example inputs and response shapes for the working registry tools:
- list_models
- get_model
- search_components
- list_relationships
The goal is to make the MCP tools easier for new users and contributors to understand. This contribution is being discussed; it has not yet been submitted or merged.

Going forward, I'd like to keep contributing through practical tests, careful reviews, documentation improvements, and eventually more implementation work as I get deeper into Meshery's architecture.
Connect with me
- GitHub: @theshantanujoshi
- LinkedIn: Shantanu Joshi
Thanks to the Meshery maintainers and contributors for making this a welcoming place to learn and build. Looking forward to contributing more!
