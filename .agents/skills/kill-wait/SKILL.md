---
name: kill-wait
description: >-
  Kill wait times. No waiting for shell or terminal. Execute steps with double
  time backoff, do 3 rounds, then declare failure if the step still has not
  succeeded. Use on every command, deploy, test, reboot, and background job.
---

# Kill wait times

Kill wait times. No waiting for shell or terminal. Execute steps with double time backoff do 3 rounds and then declare failure if the step still has not succeeded.

## Rules

1. Start the command. Do not AwaitShell, sleep, poll a terminal file, or sit idle until a shell finishes.
2. Immediately execute the next independent step.
3. If a later step needs that result, check it. If it is not ready, retry with double time backoff: round 1 now, round 2 after twice the previous interval, round 3 after twice that.
4. After 3 rounds, declare failure if the step still has not succeeded. Report what ran, what was missing, and stop retrying that step.
5. A background completion notice is a check, not a reason to start waiting.

## Do not

- `AwaitShell` or any sleep whose only purpose is to wait for a shell or terminal
- Long `block_until_ms` values that hold the turn until a build, test, reboot, or deploy finishes
- Extra confirmation waits after a reboot, push, or screenshot
