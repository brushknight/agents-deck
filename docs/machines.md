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
  member. Once it knows, it says who removed it and when, for example "attic removed this machine from
  the workspace at 14:02": in `agentctl machines`, as an information line in `agentctl doctor` (not a
  warning) and on its Machines page. The name comes only from a removal it checked (signed by a machine
  with admin scope on it), never from a machine's word alone. The line goes once it joins a workspace
  again, or when you run `agentctl machines leave` on it.
- Machines the removed one brought in are held, not removed. Any machine can introduce another to
  the workspace, so a machine you stop trusting could have brought in a second machine of its own
  before you removed it. On each member, a machine that the removed one brought into the workspace is
  cut off at once, also when another member passed it on to that member: it can't reach that member,
  the member stops calling it, and it stays in the list. Removing
  says so ("attic also brought in build-2: cut off here…"), and so do `agentctl machines`, a warning in
  `agentctl doctor` and a note on its row on the Machines page. If it is yours,
  `agentctl machines confirm build-2` lets it back with what it could do before. If it isn't,
  `agentctl machines remove build-2` takes it out. A machine that joined a member with a code made
  there is never held there. A machine you had cut off yourself before (`agentctl devices revoke`)
  stays cut off after a confirm, and the confirm says so. Machines whose introducers were removed
  before this change aren't held retroactively: check `agentctl machines` for any you don't know.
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
another machine here. Its conversation comes over, packed in one compressed archive. Its work comes
through git: the folder here is fast-forwarded to the agent's branch and commit.

- Without `--yes`, agentctl only prints the plan and changes nothing: the folder here the agent would
  resume in, how many files its conversation has and how big it is, the free disk here, the branch its
  work is on, and anything that would stop the move. Run it again with `--yes` to move it. By default
  the folder is the first folder of its project on this machine; `--folder <path>` picks another one.
  Flags go before or after the agent.
- A conversation moves when it has at most 20000 files and 4 GB. This machine needs room for the
  conversation and its packed copy plus 1 GB to spare, and the other machine room for the packed copy
  plus 1 GB. Long conversations take a few minutes: the other machine packs them first. While it
  moves, agentctl prints how far it has got: packing there, how much has arrived (every 10 seconds,
  or at each whole 10%) and how fast, then unpacking and starting here.
- Work that isn't committed and pushed doesn't move. The handover is refused until you push it, unless
  you add `--force`, which moves the conversation and leaves that work behind.
- A folder here that has changes of its own is left alone. So is one that can't be fast-forwarded. The
  answer says where the work is.
- A folder where an agent of this machine is working is refused. Stop that agent, or pick another folder.
- `--account <name>` picks the Claude account it resumes in here (by default, the default one).

Until the move is done, the agent stays on the board of the machine it left, ended and resumable, however
long the move takes. If something fails, it stays there as the same agent, and `agentctl resume
<id>@<tag>` brings it back with its title and links; the error says so. If that machine's deck restarted
in the middle of the move, the error asks you to check `agentctl ls` there instead. A move ends after 6
hours at the most. Only Claude agents move for now.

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
- `agentctl machines view-password reset` is for a password you forgot (see below).

A view is read-only, ends after 15 minutes without use or after an hour, and then asks for the password
again. The time a computer slept counts.

- `agentctl machines views` lists the machines viewing this one now, and the ones locked out.
- `agentctl machines views end <name>` ends that machine's view. Without a name it ends every view.
- A machine needs admin scope here to view this one (the scope it joined with). Lower its scope, or
  remove it, and its view ends.

To view another machine, pick it under **Viewing** at the top of the dashboard's menu. The dashboard asks
for that machine's view password. Then every page shows that machine: its agents, tools, boards,
settings and updates. A line on top says whose deck it is and how long the view has left. Nothing can
be changed while you view: the controls are off. **Leave view**, or picking this machine again, goes
back. The list also says why a machine can't be viewed: it is out of reach, viewing is off there, it
needs an update, or this machine is locked out after wrong passwords, and until when.

On the Machines page, **Let other machines view this one** sets, changes and turns off this machine's
view password. Changing it and turning it off ask for the current one; **Forgot it?** resets it without.
The card also shows which machines are viewing this one now, with **End**, which are locked out, and
when viewing is locked for every machine.

The password is typed
once, used for one check, and kept nowhere. The view is opened and read in the dashboard: `agentctl` has
no command for it. That is not a wall against a program running on this machine as you, an agent
included: it can ask for a dashboard login code and then read through a view you opened. Five wrong
passwords lock this machine out of that one for 15 minutes, and longer each time after.

What the other machine sends is treated as another machine's words. This machine keeps only the fields
a view may have, takes control characters and direction overrides out of every text, and cuts long
texts and lists, before the dashboard gets it. If that machine is removed from the workspace, or joins
again with another certificate, this machine's view of it ends.

**Wrong passwords.** Five wrong passwords lock that machine out for 15 minutes, and twice as long each
time after, up to a day. So one machine gets about 40 guesses on its first day and 5 a day after.
Nothing but time takes a wrong password back: not a right password, not a new one. What was counted is
halved for each week without a wrong password.

Wrong passwords are also counted across all machines together: 20 within an hour, or 50 within a day,
lock viewing for every machine, for an hour, then twice as long each time, up to a day. This is because
a member of your workspace can bring in new machines, and each new name would otherwise get its own five
guesses. `agentctl machines views` and `agentctl doctor` say when viewing is locked, and until when, and
`agentctl doctor` already says so when half of a day's 50 have come. One machine alone can't cause it:
its own locks keep it under 20 an hour and under 50 a day.

A member that keeps sending wrong passwords under new names can keep viewing locked. The audit log has
each one under the name it came from: remove that member (`agentctl machines remove <name>`), and the
machines it brought in are held with it. The lock then ends by itself. To end it at once, move
`view-attempts.json` out of the data folder and restart agents deck: the count is read when the service
starts, so moving the file alone changes nothing. A new or reset password does not end a lock.

You set it on the machine itself. The machine keeps a slow hash of the password, not the password. Use
a different one on each machine.

**Changing it needs the current one.** Once a password is set, `set` and `clear` ask for it first, and
so does the Machines page. A new password ends every open view. It doesn't let a locked-out machine
back in: wrong passwords stay counted, and only time takes them back.

**If you forgot it**, `agentctl machines view-password reset` sets a new one without asking for the old
one. Because it asks nothing, it is loud: every open view ends, machines that were locked out stay
locked out, the audit log gets a `view-password reset` line, and `agentctl doctor` and the dashboard
say for a day that the password was reset. Clearing the password or setting it again doesn't take that
warning away: it stays for its day.

**The first password** asks for nothing either, because there is none to ask for. So it is said too:
for a day after viewing was turned on, `agentctl doctor`, `agentctl machines view-password` and the
dashboard say when, and whether a program on this computer or the dashboard did it.

**What the password protects against, and what it doesn't.** It keeps the other machines of the
workspace from viewing this one unless they know it. No other machine can set, change or reset it over
the network. But a program that runs on this machine as you can reset it, and that includes an agent
here: agents run commands, and a machine of your workspace can prompt this machine's agents. Such a
program could also read this machine's files directly. So the view password is not a wall against a
machine that can get an agent here to run a command. What you get is that you hear about it: the audit
line, and the warning for a day after a reset or a first password. If you see one you didn't make, set
your own password again and look at `audit.log` for what asked.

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
| `agentctl machines confirm <name>` | let back a machine held since the machine that introduced it was removed |
| `agentctl machines resolve <name> --ca <fingerprint>` | settle a disputed name |
| `agentctl machines waiting` | calls waiting for a machine out of reach |
| `agentctl machines cancel <key>` | take back a waiting call |
| `agentctl machines start-on …` | where new agents start (`--tag`, `--confirm`, `--drop`) |
| `agentctl machines view-password [set \| clear \| reset]` | the password other machines need to view this one |
| `agentctl machines views [end [<name>]]` | which machines view this one, and ending a view |
| `agentctl new <folder> --on <machine>` | start an agent on another machine |
| `agentctl attach [--view] <id>@<tag>` | watch or type into another machine's agent |
| `agentctl result <agent>` | what an agent left |
| `agentctl restart <id>@<tag>` | restart another machine's agent |
| `agentctl handover <id>@<tag>` | move another machine's agent here |
