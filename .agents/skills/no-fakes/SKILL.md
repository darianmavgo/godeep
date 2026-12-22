---
name: no-fakes
description: >-
  Find and ban fake tests: mocks, stubs, hand-written models, simulators,
  in-memory stand-ins and replayed recordings that imitate hardware, firmware,
  an OS or an external service. Use when writing or reviewing tests, before
  saying anything is "tested", when a test needs something that isn't
  available (a device, a machine, a database, an API), when auditing a repo
  for fake tests, or when the user mentions fakes, mocks, stubs or
  simulators. Works in any project and language.
---

# No fakes

A test that runs against a stand-in proves one thing: the code agrees with whatever the stand-in's author assumed. When the assumption is wrong, the code and the fake are wrong together, and the test passes anyway. In godeep, the SSD driver passed every fake-firmware test while setting the wrong bit in one reply; on the real Mac the firmware stopped answering after the first message. The bug was in the assumption, so the fake had it too. That is the normal case, not the exception, and it's why fakes are banned outright rather than "used carefully".

## What counts as a fake

Anything that **stands in for a real thing outside the code under test**, whatever the mechanism:

- **Hardware:** registers, devices, firmware/coprocessors, disks, RAM disks, disk images or in-memory/generated disks used as disks (e.g. `fat.Format`, `block.MakeGPT`, `io.ReaderAt`/`io.WriterAt` disk builders), displays, framebuffers, NICs and network links, buses (I2C, SPI, PCI, USB), interrupt controllers, IOMMUs and invented address-translation callbacks (`DARTLookup`), sensors, physical memory.
- **The machine or OS:** fake `/proc`, `/sys`, `/dev` trees, fake root directories, fake clocks pretending to be hardware timers, environment hooks that point code at a fake (`FOO_ROOT=…` for tests), or tests that replay saved hardware/boot-status databases (`hardware.db` / `StatusConfirmed`) as passing tests instead of checking a real boot log.
- **External services:** databases, queues, caches, HTTP APIs, cloud services, payment providers, auth servers.
- **By any mechanism:** mocking libraries; hand-written doubles (`fake*`, `mock*`, `stub*`, `dummy*`, `spy*`, `*Simulator`, `*Emulator`, `*Model`); in-memory replacements; recorded traffic replayed as the other side (VCR cassettes, trace replays); emulators or simulators standing in for the target.

**Real environments are not fakes:** physical hardware; a real VM of the real target (Parallels, QEMU running the actual OS image, cloud instances); the real host OS; a real database or service process (local, container or staging) running the real software.

**Allowed tests:**
- Pure logic with no stand-in at all: parsers, encoders, protocol arithmetic, algorithms over plain data.
- Tests that run on a real environment.

**The boundary is the user's call.** A software-only double of the project's own software (an interface between two of its packages) may be allowed. Ask, then record each exception with its reason, for example in an allowlist. Never decide it alone.

## Find them

1. **Run the project's scanner if it has one.** In godeep: `go run ./tools/nofakes` (also run by `make test` and the pre-commit hook).
2. **Mocking libraries, by language** (`rg` or `git grep`):
   - **Go:** `gomock`, `go.uber.org/mock`, `testify/mock`, `mockery`, `go-sqlmock`, `httpmock`, `gock`, `counterfeiter`.
   - **Python:** `unittest.mock`, `MagicMock`, `patch(`, `pytest-mock`, `mocker`, `responses`, `respx`, `moto`, `freezegun`, `vcrpy`.
   - **JS/TS:** `jest.mock`, `vi.mock`, `sinon`, `nock`, `msw`, `testdouble`, `mock-fs`, `fake-indexeddb`.
   - **Java/Kotlin:** `Mockito`, `mockk`, `EasyMock`, `WireMock`, `PowerMock`.
   - **Rust:** `mockall`, `mockito`, `wiremock`.
   - **C#:** `Moq`, `NSubstitute`, `FakeItEasy`.
   - **Ruby:** `rspec-mocks`, `double(`, `webmock`, `vcr`.
   - **Swift:** `Mock`/`Fake` protocols, `URLProtocol` stubs.
3. **Names:** declarations matching `(?i)\b(fake|mock|stub|dummy|spy|sim(ulat)?|emulat)\w*` or ending in `Model`, `Double`, `Simulator`, `Emulator`, in test and non-test code.
4. **Structure, which catches what names miss:**
   - test types that implement the interfaces sitting in front of hardware or services (`Read32`/`Write32`, `ReadBlocks`, `Send`/`Recv`, repository and client interfaces)
   - in-memory replacements (map-backed repositories, SQLite `:memory:` standing in for Postgres, byte slices used as disks or framebuffers, fixture disk images)
   - fake directory trees
   - replay harnesses
   - production code with seams that only tests use (test-only roots, `if testing` branches)
5. **List every finding with `file:line`**, what it stands in for, and which tests depend on it. Count them; the user should see the blast radius before anything is deleted.

## Ban them

1. **Confirm the scope with the user** when deleting would remove a large share of the tests (say so with numbers). Then do exactly what was decided.
2. **Delete:**
   - the fakes
   - every test that uses one, directly or through helpers
   - helpers only those tests used
   - test-only seams in production code
   - fake packages and fake fixtures

   Keep pure-logic tests that share a file with fake ones. Use an AST-level tool for large repos (godeep's pruning tool deleted 61 files and trimmed 34). Rebuild and vet afterwards.
3. **Never replace a fake with another fake:** no "lighter" mock, no recorded replay, no "temporary" stub.
4. **Say what's now untested.** For every component that lost its tests, write it down in the project's status docs and its log, in plain words: "not tested against real X; needs Y". Don't report "tests pass" as if it covered them.
5. **Enforce it:**
   - a scanner in the test command and the pre-commit hook
   - an allowlist for user-approved software doubles, each line with its reason
   - the rule in every agent instruction file the repo has (`CLAUDE.md`, `GEMINI.md`, `GROK.md`, `AGENTS.md`)

## When you write code

- **Test against the real thing:** the VM, the device, the real service. A VM of the real target counts as real.
- **If no real environment can run it yet:** don't write a fake. Write the code, say in your report and in the docs that it is **untested against real hardware/services**, and say what would test it.
- **Never call fake-backed results "tested".** Never add a mocking library.
- **Testable logic** (parsing, encoding, arithmetic) can be split out and tested on plain data, without any stand-in for what it talks to.
