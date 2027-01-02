---
title: Meshery CLI Style Guide
description: Design principles and code conventions.
categories: [contributing]
aliases: [/project/contributing/contributing-cli-guide]
---

These guidelines are a collection of principles and conventions that need to be followed while designing mesheryctl commands.

## Design Principles

**1. Consistency is quality.**

- _Consistency of interaction drives a quality user experience. Whether that experience is delightful or painful is a related, but separate consideration. Meshery's behavior of user interactions should be consistent even when their user experience is poor._

Consistency is key when designing intuitive interfaces. Although `mesheryctl perf run -f <performance profile name>` may sound more intuitive, users who are experienced in using the CLI will prefer the consistent verb `apply` over `run`. This will also ensure a consistent command language making memorizing easier. Consistency should also be enforced when chaining commands and using flags.

**2. Intuitive user experiences feel natural to users.**

- _When being designed, each of Meshery's user experiences should be examined first from the user's perspective. Design user experiences that are familiar._
Command structure and command behavior should be designed in such a way that they are intuitive. Users should ideally be able to understand what a command is used for without having to extensively go through the documentation. For example, `mesheryctl design apply <design-name>` requires no further clarification as it is evident that the command will apply the design specified.

Part of delivering a great user experience is providing intuitive interfaces. In the case of `mesheryctl` takes inspiration from and delivers similar user experiences as popular CLIs do in this ecosystem, like `kubectl` and `docker`. Here is relevant `kubectl` information to reference - [Kubectl SIG CLI Community Meeting Minutes](https://docs.google.com/document/u/2/d/1r0YElcXt6G5mOWxwZiXgGu_X6he3F--wKwg-9UBc29I/edit#), [contributing to kubectl](https://github.com/kubernetes/community/blob/master/sig-cli/CONTRIBUTING.md).

**3. Design for brevity.**

- _Avoid long commands with chained series of flags._

**4. Design with automated testing in mind.**

- _Provide possibility to specify output format as json (-o json) for easy inspection of command response._

### Flags

Consistency should also be enforced when chaining commands and using flags. For example, if `mesheryctl design` has a `list` and `view` command and has an `-all` and `--output` flag, then, similar commands like `mesheryctl perf` should also support the same commands and flags and provide a consistent user experience.

#### Rational defaults overridden with flags

Default behaviour should be optimised for what users will need to do most of the time.

These assumed defaults should be easily overridden by the user with flags.

For example, `mesheryctl system context create <context name>` assumes a default platform for the created context. But this can be easily overridden with the `--platform` flag.

### User Experience: GUI vs CLI

Ideally, all functionality provided in Meshery UI should be available to users via CLI (in `mesheryctl`). Meshery strives for parity of functionality between its two clients. For example, viewing a performance profile in the GUI and with `mesheryctl perf profile <profile-name> --view` in the CLI should show the same data.

Command line interfaces offer less context to the user, which makes them inherently less intuitive compared to graphical user interfaces. Both of these user interfaces, however, are the same in that they are both clients of Meshery Server. Both clients _are_ a user experience and as such, should be attended to in the same way. The following considerations should be accounted for when designing `mesheryctl` experiences:

- Provide only relevant output. Use "debug" logs that can be accessed with `--verbose` flag wherever needed.
- Add headers to output to give context to the user.
- As mentioned [above](#flags), similar commands should behave similarly.
- Confirm steps for risky commands. For example, use the `AskForConfirmation` function which will prompt the user to type in "yes" or "no" to continue.
- Anticipate user actions. If the user creates a new context with `mesheryctl system context create` then the next action might be `mesheryctl system start` to start Meshery ot `mesheryctl system context switch` to switch context names.
- Anticipate user errors. For example, if the user types in `mesheryctl system satrt`, using the inbuilt features with the [cobra library](https://github.com/spf13/cobra), we can correct it to `start` and alert the user.

## Process

### Contributor-facing Design Artifacts

The following table outlines a set of design artifacts produced in the process of creating and implementing functional specifications.

| **Document** | **Purpose** |
| --- | --- |
| [Meshery CLI Commands & Documentation](https://docs.google.com/document/d/1xRlFpElRmybJ3WacgPKXgCSiQ2poJl3iCCV1dAalf0k/edit#) | Overarching index of all mesheryctl commands |
| [Meshery CLI Design Specification](https://docs.google.com/document/d/1Iw88bZEL_fWeajxHh0BgmhuXGKl455P4CF-vm1yCkU8/edit#) - See [Creating a Functional Specification](https://docs.google.com/document/d/1RP3IWLc-MiQS-QYasqCoVuCH7--G87p5ezE5f_nOzB8/edit) | Breakout of individual command purpose, syntax, flags, and behavior. Links to these separate, breakout documents should be pasted into the Meshery CLI Commands & Documentation doc. |
| [Mesheryctl Command Matrix](https://docs.google.com/spreadsheets/d/1q63sIGAuCnIeDs8PeM-0BAkNj8BBgPUXhLbe1Y-318o/edit#gid=0) | A spreadsheet of all commands, subcommands and flags with an indication of their implementation status would be most helpful for both documentation and planning purposes. |

### User-facing Documentation Artifacts

The following table outlines a set of design artifacts produced in the process of creating and implementing functional specifications.

| **Document** | **Purpose** |
| --- | --- |
| [mesheryctl Command Reference]({{< ref "reference/mesheryctl/_index.md" >}}) | Overarching index in the form of succinct, categorized, and tabularly displayed reference of all commands and their syntax with simple example usage. |
| `mesheryctl <name of command>` | Breakout of individual command purpose, syntax, flags, and behavior. Links to these separate, breakout documents should be available from the mesheryctl Command Reference. |

## Designing Commands

If you are working on a new command or adding a new feature on an existing command, it is recommended to setup a design spec so that other contributors can weigh in on the design before you start to code.Broader features should have a design spec made in Google Doc. Check <a href="https://drive.google.com/drive/folders/1KHtJc4ToklBQ_UUsDgAL2sVZNhOQGzbh">this Google Doc</a> out, which has detailed information on creating a Design Specification.
For small changes, communicating over the [issue tracker](https://github.com/meshery/meshery/issues) or the [discussions](https://github.com/meshery/meshery/discussions) will be helpful.

When designing for the command line interface, ask and consider the following questions.

### What the command does

- What makes sense to do from a terminal? What doesn’t?
- What might people want to automate?
- What is the default behavior? What flags might you need to change that behavior?
- What might people try and fail to do and how can you anticipate that?

### What the command is called

- What should be the command language? (`mesheryctl <command> <subcommand> [args] [flags] [value]`)
- What should be a command vs a flag?
- How can you align the language of the new command with the existing commands?

### What the command outputs

- How can you make the GUI and the CLI outputs similar?
- What should be outputted normally and what falls into debug logs?

#### Reuse the shared helpers for paginated lists

The paths below are relative to `mesheryctl/internal/cli/`. Use `root/model/list.go`
and `root/components/list.go` as examples of commands that share validation and
pagination while building different table rows.

1. Bind the Cobra flags to a struct. For example, the model list binds `--page`
   and `--pagesize` to integers with defaults of 1 and 10. Both fields use
   `validate:"gte=1"`. Use the flag spelling in the field's `json` tag so the
   validation error identifies the flag the user typed.
2. Check positional arguments in `Args`. In `PreRunE`, return the error from
   `mesheryctlflags.ValidateCmdFlags(cmd, &flags)` directly. The root command's
   `PersistentPreRunE` calls `InitValidators` from `pkg/flags`. Tests that invoke
   the subcommand in isolation also need that validator in the command context.
3. In `RunE`, pass a `display.DisplayDataAsync` value and a row builder to
   `display.ListAsyncPagination` from `pkg/display`. Populate `UrlPath`,
   `DataType`, `Header`, `Page`, and `PageSize`. In `model list`, set
   `DisplayCountOnly` from the `--count` flag. The builder receives the fetched page data
   and returns the rows for the current page along with the total count across all
   pages. Returning the page length as the total can stop pagination after the
   first page.

Keep `Page` one-based. The helper converts it to a zero-based API request.
Set `IsPage` from `cmd.Flags().Changed("page")` so an explicit `--page 1` is
distinct from the default.

| Invocation | Expected behavior with multiple pages |
| --- | --- |
| `mesheryctl model list` | Offer more pages in an interactive terminal. In a pipeline, print the first page without waiting for a keypress. |
| `mesheryctl model list --page 1` | Print only the first page, even in an interactive terminal. |
| `mesheryctl model list --count` | Print the total count without a table. |
| `mesheryctl model list --pagesize 0` | Reject the flag before fetching data. |

For examples of command tests, see `root/model/list_test.go`. The shared pagination
tests live in `pkg/display/pagination_test.go` and `pkg/display/noninteractive_test.go`.

#### Display and save a selected resource

For a `view` command, use `viewoutput.HandleViewOutput` from
`mesheryctl/internal/cli/pkg/viewoutput`. Pass the selected resource and
`cmd.OutOrStdout()` so callers can capture the formatted output with Cobra.

Start with an empty `savePath`. When the user supplies `--save`, build the
path from a sanitized filename under `utils.MesheryFolder`. Match the filename
extension to the selected format (`.json` for JSON or `.yaml` for YAML).
For example,
`mesheryctl/internal/cli/root/model/view.go` passes the path to the same
helper in both cases.

```go
return viewoutput.HandleViewOutput(
	strings.ToLower(modelViewFlags.OutputFormat),
	selectedModel,
	cmd.OutOrStdout(),
	savePath,
)
```

The helper displays the resource before saving it. Return its error even
when the terminal already shows the resource, since writing the file can
still fail.

Test both JSON and YAML with a buffer passed to `cmd.SetOut`. Without
`--save`, check that the buffer contains the selected resource and no file
appears. With `--save`, decode the buffer and the saved file and compare
their values. JSON escaping can differ between the two.

### How you explain your command

You will need to provide a short and long description of the command for the help pages and also for the Meshery Documentation.

## Proposing new features / creating a design specification

If you are working on a new command or adding a new feature on an existing command, it is recommended to setup a design spec so that other contributors can weigh in on the design before you start to code.

Broader features should have a design specification created in the form of a Google Doc. Refer to "[Process: Creating a Functional Specification or other Document](https://docs.google.com/document/d/1RP3IWLc-MiQS-QYasqCoVuCH7--G87p5ezE5f_nOzB8/edit?usp=sharing)", which has detailed information on creating a design specification.

For small changes, communicating over the [issue tracker](https://github.com/meshery/meshery/issues) or the [discussions](https://github.com/meshery/meshery/discussions) will be helpful.




