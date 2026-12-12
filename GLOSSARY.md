# Glossary

## User Sign-In (Logon)
A Windows interactive session logon event (`OnUserLogon`) initiated when a user authenticates at the Windows logon screen and enters a new interactive desktop session. Does not include workstation unlock events.

## User Sign-Out (Logoff)
A Windows interactive session termination event (`OnUserLogoff`) initiated when a user explicitly signs out of Windows, closes all running applications, and destroys the active session. Does not include workstation lock events.

## Restricted User
A managed Windows user account subject to daily screen time quotas, scheduled curfew boundaries, and forced session locks enforced by Parental Control Service.

## Admin / Unrestricted User
A Windows user account with administrative privileges or unrestricted status that bypasses quota and curfew enforcement. Monitored optionally for unauthorized access alerts.

## Session Telegram Notification
An automated push message sent to the administrator's Telegram chat upon user sign-in or sign-out, containing identity, timestamp, machine name, and screen time status.
## Admin Access Verification
An interactive Telegram security alert dispatched when an unrestricted or administrator user signs in. Contains machine name, timestamp, and an immediate remote lock action (`LOCK_SESSION:<id>`) allowing the administrator to instantly lock the workstation if the logon was unauthorized.

## Interactive Session Prompt
An administrative message dispatched into an active user session requiring user acknowledgement (confirmation or decline with an optional explanatory reason) within a defined countdown window.

## Prompt Turnaround Duration
The elapsed duration between the initial presentation of an Interactive Session Prompt on the user screen and the receipt of the user response or expiration timeout.

## Offline Notification Queue
A persistent local storage repository retaining system alerts and session lifecycle notifications during periods of host network unavailability, preserving original event occurrence timestamps until network connectivity is restored.

## Person
A chat participant on the VPS: the parent or one child. A child's Windows SID is kept only as an opaque reference; removing the child from the PC disables the person and makes their chats read-only.

## Conversation
A group (the family) or a direct chat between the parent and a child. Members are participants or observers; the parent observes every conversation they are not part of.

## Card
A chat message that shows a request or decision (extra time, schedule change, day off, turn, second phone) with the PC's real state. A final state is never moved back to pending.

## Snapshot
The PC's periodic picture of itself sent to the VPS (remaining time, today's window, who is signed in, link mode). Counts down in the chat only while the PC is online and the snapshot is under 2 minutes old.

## PC Session
The way the chat opens on the PC: a single-use 60-second token issued for the owner of the TCP connection, traded for a 12-hour cookie. Identity comes from the Windows session, never from the request.

## Link Gate
The PC's single rule about a child's phone link: None, Capped (only the free minutes) or Cover. It is applied to every enforcement and child-facing allowance number.

## Cover
The full-screen QR window shown when a Required child has used the free minutes without a linked phone.

## Retention
How long chat messages and photos are kept on the VPS (default 3 months); a daily job deletes older ones and never touches persons, devices or passkeys.

## Observer
A conversation member who reads but does not speak and leaves no read receipt (the parent in a child's direct chat).
