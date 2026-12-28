# Several machines

One deck can show agents from more than one computer: a laptop, a desktop, a home server. The machines
form a **workspace**. Each one runs its own agents, and every screen shows all of them. A tile carries
its machine's letter, and an agent on another machine has an id like `k3f9a2@a`, where `a` is that
machine's tag.

This page covers the tasks: add a machine, remove one, move an agent, choose where new agents start, and
what to do when something is wrong. [protocol.md](protocol.md#machines-multi-node) has every detail and
the security rules. The browser has the same steps under **Machines** ([features.md](features.md#machines-in-the-browser)).

## Before you start

Every machine runs `agentctl` with the network listener on: `agentctl settings network on` (it is the
same listener phones and boards use). Machines reach each other on TCP port **7341**, so it must be open
in each machine's firewall ([install.md](install.md#several-machines)). Nothing else is opened, and
the dashboards stay on `127.0.0.1`.

## Add a machine

1. On any machine already in the workspace (or on the first machine), run `agentctl machines invite`.
   It prints a join code, the line to run on the new machine, and this machine's CA fingerprint. The
   code works once and for 5 minutes; a new code cancels the one before it.
2. On the new machine, run `agentctl machines join <address> <code>`. The address is the first
   machine's host name or IP address (`:7341` is added for you).

The code has two parts: a secret, and the start of the first machine's fingerprint. The new machine
checks that fingerprint before it sends the secret, so a machine in the middle can't pose as the one
you meant. If it doesn't match, nothing is sent and the join stops.

Joining one member joins the whole workspace: the other members are told about the new machine and link
with it as soon as they can reach it. `agentctl machines` lists them. A machine that is already in a
workspace can't join another one; run `agentctl machines leave` on it first.

Each machine gets full control on the others: it can start, stop and move their agents.

## Remove a machine, or leave

- `agentctl machines remove <name>`, on any member, takes that machine out of the whole workspace.
  Every member stops letting it in; members that are out of reach do so when they are back. If the
  removed machine can be reached, it is told and leaves. If not, it learns when it next tries to reach a
  member.
- `agentctl machines leave`, on the machine itself, takes it out and tells every member. Projects, links
  and the map on it start empty again, since they belonged to the workspace. On a machine that isn't
  linked with another one yet, but has an introduction under way or members still listed (an
  introduction that ran out, its only link removed), leave only cancels the introductions and forgets
  that list: nothing on it is emptied.

Both ask before they act. Add `--yes` to skip the question, for example in a script; without a terminal
to ask on and without `--yes`, they do nothing.

To bring a removed machine back, invite it again with a new code.

## Work with another machine's agents

Most commands take an id with a tag (`k3f9a2@a`), or the agent's name, just as for an agent on this
machine. Answering, prompts, interrupts and stops go to the agent's machine.

- **Start one there:** `agentctl new <folder> --on <machine>`. The folder is a path on that machine.
- **Watch or type into it:** `agentctl attach <id>@<tag>` shows its terminal here, and you can type into
  it. `agentctl attach --view <id>@<tag>` only watches. Ctrl-Q detaches. Typing needs `act` scope.
- **See what it left:** `agentctl result <agent>` shows its branch, the files it changed, its last answer
  and its links. `--diff` shows the changes, and `--get <path> [-o <file>]` copies one file from its
  folder here.
- **Restart it:** `agentctl restart <id>@<tag>` restarts it on its machine so its tools load again. It
  doesn't wait for the restart to finish: `agentctl ls` shows when the agent is back.

## Move an agent to this machine

`agentctl handover <id>@<tag>`, run on the machine the agent moves to, brings a Claude agent from
another machine here. Its conversation comes over. Its work comes through git: the folder here is
fast-forwarded to the agent's branch and commit.

- agentctl first says which folder here the agent resumes in, and asks you to confirm. By default that
  is the first folder of its project on this machine; `--folder <path>` picks another one. `--yes`
  skips the question.
- Work that isn't committed and pushed doesn't move. The handover is refused until you push it, unless
  you add `--force`, which moves the conversation and leaves that work behind.
- A folder here that has changes of its own is left alone. So is one that can't be fast-forwarded. The
  answer says where the work is.
- A folder where an agent of this machine is working is refused. Stop that agent, or pick another folder.
- `--account <name>` picks the Claude account it resumes in here (by default, the default one).

Until the move is done, the agent stays on the machine it left, ended and resumable. If something fails,
`agentctl resume` there brings it back. Only Claude agents move for now.

## Choose where new agents start

Without a machine named, an agent starts on this machine. A project's agent starts on a machine that has
the project's folder, in this order:

1. a tag rule: `agentctl machines start-on --tag ios laptop` sends agents of projects tagged `ios` to
   the laptop;
2. the workspace's default: `agentctl machines start-on attic`, or `start-on here` for the machine you
   start from;
3. this machine;
4. the machine with the fewest agents running.

The answer of every start says why it went where it did. The rules are shared by every machine. A rule
another machine wrote only moves starts of projects that also have a folder on this machine once you
trust it here: `agentctl machines start-on --confirm` shows the rules and trusts the ones shown.
`agentctl machines start-on --drop <rule>` removes one rule, as it was shown.

## Let other machines view this one

Another machine of the workspace can show this machine's dashboard, agents and settings only when
this machine has a **view password**. Without one, viewing is off. That is how every machine starts.

- `agentctl machines view-password set` asks for the password twice and doesn't show it. It needs at
  least 12 characters. `--generate` makes one and prints it once.
- `agentctl machines view-password clear` turns viewing off again.
- `agentctl machines view-password` says whether one is set, and since when.

A view is read-only, ends after 15 minutes without use or after an hour, and then asks for the password
again. Five wrong passwords lock that machine out for 15 minutes, and longer each time after.

- `agentctl machines views` lists the machines viewing this one now, and the ones locked out.
- `agentctl machines views end <name>` ends that machine's view. Without a name it ends every view.
- A new password ends every view and lifts every lock.

To view another machine, pick it under **Viewing** at the top of the dashboard's menu. The dashboard asks
for that machine's view password. Then every page shows that machine: its agents, tools, boards,
settings and updates. A line on top says whose deck it is and how long the view has left. Nothing can
be changed while you view: the controls are off. **Leave view**, or picking this machine again, goes
back. The list also says why a machine can't be viewed: it is out of reach, viewing is off there, it
needs an update, or this machine is locked out after wrong passwords, and until when.

On the Machines page, **Let other machines view this one** sets, changes and turns off this machine's
view password, shows which machines are viewing it now with **End**, and which are locked out.

The password is typed
once, used for one check, and kept nowhere. The view is open in the browser only: `agentctl` and agents
on this machine can't read through it. Five wrong passwords lock this machine out of that one for 15
minutes, and longer each time after.

You set it on the machine itself: no other machine can set or change it. The machine keeps a slow hash
of the password, not the password. Use a different one on each machine.

## When something is wrong

**A machine is out of reach.** Its agents turn grey and dashed on every screen. A start, an answer, an
interrupt or anything else that only makes sense now is refused at once, and you are told since when the
machine has been away. Queued prompts and edits wait, and go out when the machine is back. A call that
waits more than a day is dropped, not sent.

- `agentctl machines waiting` lists the calls that wait, and the answers that came back.
- `agentctl machines cancel <key>` takes a waiting call back before it goes.

After 10 minutes away, the screens ask what to do. You can turn that off (`onAway` in Settings).

**`agentctl doctor` warns about a clock.** Another machine's clock is more than 30 seconds off. Turn on
automatic date and time on both machines; neither is taken as the right one. The warning ends once they
agree.

**A name is disputed.** `agentctl machines` says a name "was offered with two CAs" when two different machines
claimed the same name, for example two computers both called `studio`. Below that line it shows both CA
fingerprints: the one in the record this machine holds, and the one another member sent. Until you settle
it, nothing written in that name is taken in, and no new machine can join under it. To find the real one,
run `agentctl machines` on the machine you know is `studio`: its first line shows its CA fingerprint.
Then:

- `agentctl machines resolve studio --ca <fingerprint>` keeps that machine and drops the other, or
- `agentctl machines remove studio` removes the name altogether.

Only an admin on this machine can do either.

## Commands

| command | what it does |
|---|---|
| `agentctl machines` | the machines of this workspace, whether each is reachable, and since when it isn't |
| `agentctl machines invite` | a one-time code for a new machine |
| `agentctl machines join <address> <code>` | join the workspace of the machine at that address |
| `agentctl machines remove <name> [--yes]` | take a machine out of the workspace (asks first) |
| `agentctl machines leave [--yes]` | take this machine out of the workspace (asks first) |
| `agentctl machines resolve <name> --ca <fingerprint>` | settle a disputed name |
| `agentctl machines waiting` | calls waiting for a machine out of reach |
| `agentctl machines cancel <key>` | take back a waiting call |
| `agentctl machines start-on …` | where new agents start (`--tag`, `--confirm`, `--drop`) |
| `agentctl machines view-password [set \| clear]` | the password other machines need to view this one |
| `agentctl machines views [end [<name>]]` | which machines view this one, and ending a view |
| `agentctl new <folder> --on <machine>` | start an agent on another machine |
| `agentctl attach [--view] <id>@<tag>` | watch or type into another machine's agent |
| `agentctl result <agent>` | what an agent left |
| `agentctl restart <id>@<tag>` | restart another machine's agent |
| `agentctl handover <id>@<tag>` | move another machine's agent here |
