# Task 2: ChildStatus call sites after the phone-link cap

| Call site | Decision |
|---|---|
| UsageMonitorWorker (tick) | ChildAllowance (enforcement) |
| SessionTracker x4 (login deny, logon banner, Telegram remaining, unlock check) | ChildAllowance (enforcement) |
| RequestState.BuildAsync | ChildAllowance (child-facing) |
| TurnRules.SlotFor / SlotNow | ChildAllowance (user passed; none keeps ChildStatus) |
| TurnService next-in-line | ChildAllowance |
| WebServerHost Telegram status line, agent status | ChildAllowance (child-facing) |
| WebServerHost admin dashboard sessions + children | real ChildStatus plus a `capped` flag |
| BonusGrant.Allowance | ChildStatus (a grant raises the real total; the cap still applies on read) |

`LinkRuntime.TunnelConnected` defaults to false (no limit) and must be set by the tunnel worker (Task 7/8 wiring).
