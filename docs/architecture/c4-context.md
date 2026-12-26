# C4 level 1: the system and what it talks to

The deck from the outside: who uses it, what it watches and drives, and where it reaches out. One box
is agents deck itself; everything around it is a person, a program or a device it talks to.

```mermaid
flowchart TB
  you(["You<br/>run agents, answer them, watch them"])

  subgraph mac["Your computer"]
    deck["agents deck<br/>(agentctl)<br/>knows every agent and what it needs from you"]
    agents["Coding agents<br/>Claude Code, Codex, in tmux<br/>or Orca, herdr, cmux, iTerm2"]
    browser["Browser<br/>the dashboard on 127.0.0.1"]
    menubar["Menu bar app<br/>(tray on Linux)"]
    mcpclient["An orchestrating agent<br/>uses the deck's MCP tools"]
  end

  panel["Desk panel<br/>Flutter, on the network"]
  boards["Boards<br/>ESP32 screens, knobs, LEDs"]
  telegram["Telegram<br/>the Bot API"]
  nodes["Other machines<br/>more decks in your workspace"]
  releases["GitHub releases<br/>new versions and firmware"]

  you -->|"looks, answers, prompts"| browser
  you --> menubar
  you --> panel
  you --> boards
  you -->|"chats with an agent"| telegram

  deck -->|"starts, types into, reads the screen<br/>(tmux keys, the harness apps)"| agents
  agents -->|"hooks and status line<br/>(agentctl on the unix socket)"| deck
  browser -->|"HTTP on 127.0.0.1, login cookie"| deck
  menubar -->|"HTTP over the unix socket"| deck
  mcpclient -->|"MCP with a token"| deck
  panel -->|"HTTPS, TLS 1.3,<br/>device certificate"| deck
  boards <-->|"Deck Link: USB serial,<br/>Bluetooth LE or Wi-Fi"| deck
  deck <-->|"HTTPS long poll"| telegram
  deck <-->|"HTTPS, TLS 1.3,<br/>node certificate"| nodes
  deck -->|"HTTPS: checks and downloads"| releases
```

| who or what | what it does with the deck |
|---|---|
| you | start agents, see which one needs you, answer a question, send or queue a prompt, from any surface |
| coding agents | Claude Code and Codex sessions; the deck starts them in its own tmux server (or finds the ones you started by hand, in tmux or in Orca, herdr, cmux, iTerm2), types prompts and answers into them, and reads their transcripts. Claude Code tells the deck what happens through its hooks and status line |
| browser | the dashboard, served by `agentctl` on `127.0.0.1` only, after a one-time login link from `agentctl web` |
| menu bar app | the deck in the macOS menu bar or the Linux tray; talks to `agentctl` on the same computer, nothing on the network |
| orchestrating agent | an agent that drives other agents through MCP (`POST /mcp` on the dashboard, or `agentctl mcp` on the socket), with an MCP token and its scope |
| desk panel | a touch screen on the desk, a paired device on the network listener |
| boards | small ESP32 devices with a screen, a knob or LEDs, on Deck Link: USB serial, Bluetooth LE, or Wi-Fi after pairing over USB |
| Telegram | a chat with one agent; the deck polls the Bot API |
| other machines | other computers in your workspace; each is a paired device of kind `node` on the other's network listener |
| GitHub releases | where the update check and firmware downloads come from |

Nothing reaches the deck from the network without TLS 1.3 and a device certificate, and the dashboard
stays on `127.0.0.1`. The full model is in [protocol.md](../protocol.md#devices-and-security).

Next level: [containers](c4-containers.md).
