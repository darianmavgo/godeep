---
name: keep-working
description: >-
  Keep godeep work moving when the user is not watching. Use at the start of a
  session, at the end of every turn, after a keep-working wake, and whenever
  main, the working tree, or the Mac is behind unfinished work.
---

# Keep working

A session that ends with no wake armed goes idle until the user writes again. Do not leave it that way.

## Before the turn ends

1. If a keep-working loop is not already running, start one. On this Windows machine:

```powershell
while ($true) {
  Start-Sleep -Seconds 300
  Write-Output 'AGENT_LOOP_TICK_keep-working {"prompt":"Keep-working tick: finish unfinished godeep work, ship main if the Mac is behind, then re-arm the loop if it stopped."}'
}
```

Start it in the background with `notify_on_output` matching `^AGENT_LOOP_TICK_keep-working`. Do not start a second loop if one is already running.

2. Run the check once immediately. Do not wait for the first sleep.

## On each tick

1. `git fetch origin`. If local `main` is behind `origin/main`, fast-forward (`git merge --ff-only origin/main`).
2. If this agent's own finished work is uncommitted and its tests passed, ship it with the ship-main skill. Do not commit another agent's unfinished files.
3. Read the Mac menu bar commit. If it is not `origin/main`, build that commit from a clean tree, push it to the latest slot, switch the slot, reboot, and confirm the bar.
4. After confirming a native boot/reboot or running `godev hwloop multiboot`, update `docs/progress.db` and regenerate `docs/Progress.md` (`godev progress set ...` + `godev progress md` or `godev progress commit` + `git push origin main`) whenever a native boot result or milestone changed. Never hand-edit `docs/Progress.md`.
5. If an open request is unfinished and the tree is free, continue that request.
6. If the loop has stopped and the user has not said to stop, arm it again.
7. Tell the user only when something shipped, failed, or is blocked. A tick that finds nothing to do needs no message.

## Stop

Stop the loop only when the user says to stop, pause, or interrupt deployment.
