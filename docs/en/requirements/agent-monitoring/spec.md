# Agent execution monitoring and scheduling analysis

English | [繁體中文](../../../requirements/agent-monitoring/spec.md)

Live monitoring, historical comparison and read-only alerts are in place, and the existing dispatch policy is unchanged. Models and token consumption are managed by your LLM gateway. Existing reports, the cost page and contracts stay compatible.

## User guide

1. Confirm the workspace and consuming project in the top bar. **Run summary** in the overview shows the last 24 hours by default. Read the last update, time zone and data gaps first, then choose a page under **Monitoring**.
2. In **Live monitoring**, look at the number queued, the longest wait and the slots available first, then open a task to see its path. To hold the display still, select **Pause 5-second refresh**, and resume when you are done. This pauses polling on this screen only.
3. In **Agent performance**, choose an upstream agent, published target, agent group, or Agent / Skill / Harness version. **Project usage** compares by consuming project and has a heatmap. Choose the period and granularity, select **Compare with previous** if needed, open **Filters** and select **Apply**. Select several rows and switch to **Trend** to compare them. **Results and breakdown** and **Alerts** use the same conditions.
4. For example, if A fails and the task is reassigned to B and succeeds, the project's service and the published target each count one success. Select A's failure count to find failures by attempt end time, then open the task drawer to confirm the order of A and B. In **Task history**, choose attempts by end time to find an agent's results, or tasks by completion to find final results. You can narrow by ID, result or reason.
5. On the performance or project page, choose a report and select **Export CSV**. You can also choose **Time series** or **Failure reasons**. Task history is exported from its list with the same filters and covers every matching record. Check the period and scope before exporting.

## Statistics and queries

- Following the [counting decision](../../../adr/0022-invocation-counts.md) (Chinese), projects, published targets and upstream agents are kept apart. Published targets include direct publications and agent groups. You can compare one agent across entry points and trace each dispatch.
- Shows the number of calls or attempts, success rate, failure rate, retry rate, reassignment rate and first-attempt success rate, with denominators, sample counts and the reporting period.
- Task response time, queue time and attempt duration show the average, P50, P95 and P99, plus total run time in the period. For scheduling analysis, look at P95 and the success rate first.
- Live monitoring refreshes every 5 seconds by default. It shows connection and dispatch availability, slots and utilization, number queued and longest wait, active tasks and dispatch paths. The last 5, 15 and 60 minutes can be compared for throughput, success rate and average duration.
- Historical queries offer today, yesterday, the last 7 days, the last 30 days, a custom period and comparison with the previous one.

## Task tree and attributing results

A project lists external invocations, internal delegations and execution attempts separately. If one external call leads a manager to delegate five subtasks and all succeed the first time, the three are 1, 5 and 6. Task history can be expanded along parent-child relations to see how many tasks the manager delegated, and each task's dispatch records and attempt durations. Retrying a subtask only adds attempts.

The service success rate looks at the final result of external calls. The agent success and failure rates share one denominator: successes, agent execution failures, execution timeouts and disconnections clearly attributable to the agent. User cancellation, Gateway errors, waiting for input, timing out in the queue before dispatch and unknown reasons are listed separately and never enter the agent's denominator. Without valid samples, "No data" is shown. Each result and reason is kept, and earlier attempts must not be inferred from the task's final result.

## Authorization and capacity

Queries, details and exports share the authorization below, and the Gateway checks it every time. Seeing a menu item does not mean you may see the data.

| Effective role | What can be read |
| --- | --- |
| superadmin, workspace admin or audit at the workspace level | All projects in each workspace they are granted. The platform view combines only granted scopes |
| project admin | Explicitly granted projects. A parent project gives no access to its subprojects, nor a subproject to its parent |
| Only member, or no grant for the given scope | Queries and exports are refused (403) |

The full capacity of a shared upstream requires read access to the publication's source and all subprojects, including archived ones. When access or observations are missing, do not treat missing values as idle. The busy rate is occupied slot-seconds divided by the observable online slot-seconds in the same period, and no rate is shown when the denominator is zero. Historical capacity of the whole upstream is not split by version or published target.

Live views show slot utilization. Historical views show the time-weighted busy rate, peak concurrency, average idle time, completions per hour, daily and weekly heatmaps, how long saturation lasted and the number of consecutive failures. Where evidence of slots or online time is missing, the data is marked as insufficient.

Read-only alerts cover a falling success rate, P95 departing from the baseline of the past seven days, repeated peak saturation, uneven group load and too few samples. Each shows its calculation period, basis, sample count and related tasks you can open. Alerts do not change routing or weights.

## Time attribution and comparison

Times are based on UTC. A single workspace divides days by its own setting. Without a setting, or when the effective scope crosses workspaces, Asia/Taipei is used. A custom period includes its end date: the admin console queries up to midnight of the following day, excluding that instant. Screens and exports state the time zone, period, unit and time basis.

| Metric | Attributed to |
| --- | --- |
| External invocations, internal delegations | When each task was accepted |
| Attempts, retry rate and reassignment rate (denominator: dispatches) | When dispatched |
| Completions, service success rate, task response time, queue time | When the task reached a final state |
| Agent success rate, failure rate, first-attempt success rate, attempt duration (dispatch to end) | When that attempt ended |
| Busy rate, slot occupancy | Split across periods by the actual occupied interval |

You can compare today with the same time yesterday, this week with the same part of last week, the last 7 days with the 7 before, the last 30 days with the 30 before, and custom periods. When comparing several agents or versions of one agent, the filters and time range stay the same. Only Agent, Skill and Harness versions with evidence for that execution are used. What cannot be proved is marked unknown.

## Alerts

Thresholds are fixed for now. When filtered by upstream, type or version, the agent success rate and attempt duration are evaluated. Otherwise the external service success rate and task response time are used. Alerts appear only in the admin console, without external notifications or automatic scheduling.

| Condition | Alert |
| --- | --- |
| Success rate below 95% / below 90% | Warning / critical, whichever is more serious |
| 3 consecutive agent failures | Check the most recent failure reasons |
| P95 more than twice the baseline of the last 7 days | Investigate rising response time |
| Utilization above 90% for 10 minutes | Sustained high load |
| 2 saturated intervals | Repeated saturation |
| A group is specified without a single agent, it has at least two members, all have a busy rate, and the highest and lowest differ by more than 30 percentage points | Uneven group load |
| Queued for more than 60 seconds | Waiting too long |
| Fewer than 30 valid samples for a rate | Too few samples. No judgement on rates yet |

## Data compatibility and backfill

Minute, hourly and daily statistics follow the [asynchronous aggregation decision](../../../adr/0023-asynchronous-agent-statistics.md) (Chinese). Tables, fields and APIs are only added compatibly, keeping existing Flyway versions, the v1 contract and the way older agents and SDKs work. Large backfills and aggregation run outside the dispatch flow.

Historical durations and results are checked separately. A known start and end gives a duration, and a result is backfilled only with clear evidence of completion. Unknown counts as neither success nor failure. Check the number of valid records, coverage and update time. Without a date from which data is complete (completeSince), the first record does not mean there was no activity before it.

## Check usage

- In **Project usage**, choose a parent project. By default only that project is shown. Choose **Projects you can access from the same publisher** to list the visible parent project, subprojects and total by publication source. Choose again after switching workspace or project. Opening the details of one project narrows the query, and exports use the same scope.
- In the task details, look at the time from dispatch to end for each attempt. Total slot-seconds assume that each dispatch uses one slot, and the number of valid attempts is shown too. This estimate includes handover time and cannot show the upstream's actual computing time.
- When you look at **Dispatched, not finished** in live monitoring and the overview, check those confirmed as started separately from those whose start is unknown. Where old data has no reliable date from which it is complete, leave it as unknown.

## Current limits and retention plans

- **Start of work and timeouts**. Current events have no evidence of the actual start, so a dispatched task may not have begun. The live risk check covers active tasks due within a minute or already overdue. The deadline is the task's creation time in the [reaper](../../../../internal/scheduler/reaper.go) plus the Gateway's task timeout (GATEWAY_TASK_TIMEOUT, 30 minutes by default). When deadlines are missing, an empty list does not rule out risk.
- **Data retention**. 90 days for details, 7 days for minutes, 180 days for hours and 3 years for days are planned values, and this automatic cleanup is not enabled yet. Queries may still need details, so fallback queries and rebuilding must be verified before anything is deleted.
- **Later plans**. Custom alert thresholds per workspace are left for later. Current alerts send no external notifications and do not adjust weights or routing.

For screen integration, see the [workbench rules](../../../../ui/admin/DESIGN.md#監控與分析). For data sources, see [architecture and API](../../../requirements/agent-monitoring/architecture.md). For upgrades and open checks, see the [delivery plan](../../../requirements/agent-monitoring/plan.md) (all Chinese).
