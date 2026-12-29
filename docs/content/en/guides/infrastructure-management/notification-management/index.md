---
title: Managing Events with Notification Center
description: Meshery tracks operations performed on your infrastructure and workloads, and provides notification of environment issues, application conflicts with infrastructure configuration, policy violations, and so on.
aliases: 
- /guides/events-management
categories: [infrastructure]
---

Meshery records an event for each activity that affects your designs and infrastructure, whether you started it or Meshery did on its own, such as a deployment, a validation, a relationship evaluation, or a MeshSync error. The Notification Center is where you review those events and act on them.

## Open the Notification Center

Click the bell icon in the header of Meshery UI. When you have unread errors, a red badge on the icon counts them. With no unread errors, a yellow badge counts unread warnings.

<a href="./images/find-notification-center.gif">
  <img src="./images/find-notification-center.gif" alt="Opening the Notification Center" style="max-width: 600px; width: 100%; height: auto; margin-top: 10px;" />
</a>

## Read a notification

Each notification summarizes what happened. Depending on the event, it includes:

- The action performed, such as saving a design or running a dry run.
- The affected components, such as Deployments or MeshSync.
- Validation results or errors, such as invalid values or missing fields.
- Relationship updates, showing how components are linked.
- Links to the related design or to more detail.

Expand a notification to see its full description. Meshery highlights critical, actionable events in red. Timestamps use your device's time zone.

An error notification lists the error's probable causes. When Meshery knows which remediations address which cause, each cause is shown with its own remediations, and the cause Meshery found most likely is listed first and marked **Likely cause**. A remediation a client may run for you is labelled **Requires approval** or **Runs automatically**. The error's code links to its page in the [error code reference]({{< ref "reference/error-codes.md" >}}).

A problem that keeps happening, such as a Kubernetes connection Meshery cannot reach, is one notification rather than one per attempt. Its summary shows how many times it occurred (for example `×4`) and when it was last seen. When the problem clears, Meshery records that the condition was resolved, and the notification is marked **Resolved**.

<a href="./images/description.png">
  <img src="./images/description.png" alt="Event descriptions" style="max-width: 600px; width: 100%; height: auto; margin-top: 10px;" />
</a>

<a href="./images/timestamps.png">
  <img src="./images/timestamps.png" alt="Notification timestamps" style="max-width: 600px; width: 100%; height: auto; margin-top: 10px;" />
</a>

## Find the notifications you need

Type in **Filter Notifications** to search, or filter by **severity**, **status**, **action**, **category**, and **author**. Meshery builds the action, category, and author options from the events your server has received.

<a href="./images/notification-filter.gif">
  <img src="./images/notification-filter.gif" alt="Filtering notifications" style="max-width: 600px; width: 100%; height: auto; margin-top: 10px;" />
</a>

| Severity | Filter value | Use it for |
|---|---|---|
| Info | `informational` | General updates. |
| Success | `success` | Actions that completed. |
| Warning | `warning` | Potential issues. |
| Error | `error` | Failures that need your attention. |

| Status | Filter value | Meaning |
|---|---|---|
| Unread | `unread` | Notifications that are not marked as read. |
| Read | `read` | Notifications marked as read. Opening a notification does not mark it as read. |

## Act on notifications

- **Mark as read or unread:** select notifications and click **Mark selected notifications as read** or **Mark selected notifications as unread**. The notification status endpoints (`PUT /api/system/events/status/{id}` and `PUT /api/system/events/status/bulk`) accept only `read` and `unread`; any other status is rejected with `400 Bad Request` and the notification is left unchanged.
- **Delete:** select notifications and click **Delete selected notifications**, or delete a single one from its own menu.
- **Clear all notifications:** delete every notification, including read notifications and those hidden by filters or not loaded yet. If deletion fails, use **Retry** to continue.
- **Share:** open a notification's share menu to send it to teammates or post it.

<a href="./images/notification-share.png">
  <img src="./images/notification-share.png" alt="Sharing a notification" style="max-width: 600px; width: 100%; height: auto; margin-top: 10px;" />
</a>

## Who triggered a notification

The avatar on a notification shows who triggered it.

<a href="./images/avatar-icons.png">
  <img src="./images/avatar-icons.png" alt="Avatar Icons" style="max-width: 600px; width: 100%; height: auto; margin-top: 10px;" />
</a>

| Icon Type                       | Meaning                                                                 |
|----------------------------------|-------------------------------------------------------------------------|
| Meshery logo only               | System-triggered event - initiated automatically by Meshery (e.g., syncing errors, import failures). |
| User avatar + Meshery logo      | User-triggered event - the user performed an action, and Meshery processed it (e.g., registering a Kubernetes context). |
| User avatar only (rare)         | User-triggered event with no system action involved. |

Meshery shows the user's avatar when the event carries a user ID and Meshery can look that user up, and the Meshery logo when the event carries a system ID.

<details close><summary>Visual Representation of System/User-triggered Notifications</summary>
  <br>

  <figure>
    <figcaption>
      1. 🟢 Meshery-only (System-triggered) Notification
      <a target="_blank" href="https://playground.meshery.io/extension/meshmap?mode=design&design=a7310bb4-e642-4e4e-807a-dbb602228f07">
        (open in playground)
      </a>
    </figcaption>
  </figure>
  <div id="embedded-design-a7310bb4-e642-4e4e-807a-dbb602228f07" style="height:30rem;width:100%;"></div>
  <script src="./images/meshery-triggered.js" type="module"></script>

  <figure>
    <figcaption>
      2. 👤+🌐 User + Meshery (User-triggered) Notification
      <a target="_blank" href="https://playground.meshery.io/extension/meshmap?mode=design&design=a96a3008-9c36-4862-b1e3-20cc2c35ca89">
        (open in playground)
      </a>
    </figcaption>
  </figure>
  <div id="embedded-design-a96a3008-9c36-4862-b1e3-20cc2c35ca89" style="height:30rem;width:100%;"></div>
  <script src="./images/user-triggered.js" type="module"></script>

</details>

## Read events from the command line

`mesheryctl event list` shows the same events in a terminal, newest first. It takes the severity, status, category and action filters described above:

```bash
# Failures only
mesheryctl event list --severity error,critical

# Unread events about connections
mesheryctl event list --category connection --status unread
```

Add `--output-format json` for the full events, including the details of an error. See the [command reference]({{< ref "reference/mesheryctl/event/list.md" >}}) for all options.

To stream newly published events in real time without polling, run `mesheryctl event watch`. It supports `--severity`, `--category`, and `--action` filters, and `--output-format json` emits newline-delimited JSON:

```bash
# Stream errors and critical events as they happen
mesheryctl event watch --severity error,critical

# Stream connection events as newline-delimited JSON
mesheryctl event watch --category connection --output-format json
```

See the [watch command reference]({{< ref "reference/mesheryctl/event/watch.md" >}}) for all options.

## How long Meshery keeps notifications

Your provider decides how long notifications are retained. To clear notifications sooner, delete them.

For how the Notification Center is built, see the [contributor guide]({{< ref "project/contributing/ui/notification-center/index.md" >}}).

{{< related-discussions tag="meshery" >}}
