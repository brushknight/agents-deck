import 'dart:async';

import 'package:flutter/foundation.dart';
import 'package:flutter/widgets.dart';

import '../data/deck_commands.dart';
import '../data/model/account.dart';
import '../data/model/agent.dart';
import '../data/model/command_result.dart';
import '../data/model/pet.dart';
import '../data/model/snapshot.dart';
import '../data/model/state.dart';
import '../rules/formats.dart';
import '../atoms/agent_button.dart';
import '../atoms/back_button.dart';
import '../atoms/eyebrow.dart';
import '../atoms/machine_letter.dart';
import '../atoms/fit_name.dart';
import '../atoms/segment_bar.dart';
import '../atoms/status_pill.dart';
import '../art/critter_art.dart';
import '../atoms/critter_sprite.dart';
import '../molecules/agent_mascot.dart';
import '../molecules/card_frame.dart';
import '../molecules/level_bar.dart';
import '../molecules/subagent_rows.dart';
import '../molecules/usage_row.dart';
import '../atoms/pet_hearts.dart';
import '../rules/agent_words.dart';
import '../rules/levels.dart';
import '../rules/machines.dart';
import '../rules/press_flash.dart';
import '../rules/status_words.dart';
import '../tokens/deck_hud.dart';
import '../tokens/page_colors.dart';
import 'hat_picker.dart';
import 'pet_view.dart';
import 'prompt_panel.dart';

/// How long the "sent" invert holds before the card closes itself.
const _sentHold = Duration(milliseconds: 600);

/// An agent's page, full screen on the desk panel and in the menu bar. It
/// follows the live state: a prompt that appears, changes or gets answered
/// at the terminal swaps the layout in place; an agent that disappears
/// shows "gone" and the card closes.
///
/// At the top left its pet (tap it for the pet's own page) or, with no pet,
/// its critter (tap it for the hat picker); beside it the status, the name
/// in a serif and the session's title, and the pet's hearts and level.
///
/// * running / idle / error / exited / starting: what it does now (or how
///   it ended), the last prompt or answer, the context, and the actions.
///   With two Claude accounts or more, a line over the buttons continues
///   the conversation in another one.
/// * waiting: the prompt panel (permission, question or free text).
///
/// Only the card is rounded; buttons, chips and boxes are square.
class AgentDetail extends StatefulWidget {
  /// The old constructor: takes the whole deck and reads the parts from it.
  /// The agent's page (`AgentPage`) uses [AgentDetail.parts].
  AgentDetail({
    super.key,
    required AgentsSource source,
    required this.agentId,
    required this.onClose,
    this.onVisible,
    this.showBack = false,
    this.menuBar = false,
  }) : snapshot = source.snapshot,
       commands = source,
       accounts = source.accounts,
       refresh = source.refresh;

  /// The live state, the commands, and the two reads it makes: the
  /// accounts (when the agent has one) and a fresh state after a prompt
  /// changed under it.
  const AgentDetail.parts({
    super.key,
    required this.snapshot,
    required this.commands,
    required this.accounts,
    required this.refresh,
    required this.agentId,
    required this.onClose,
    this.onVisible,
    this.showBack = false,
    this.menuBar = false,
  });

  /// The live fleet state; the page follows it.
  final ValueListenable<AgentsSnapshot> snapshot;

  /// What the page's buttons do.
  final DeckCommands commands;

  /// The Claude accounts set up on the Mac (for "continue on …").
  final Future<List<AgentAccount>> Function() accounts;

  /// Asks for the state again at once (after a 409, so the new prompt
  /// shows).
  final Future<void> Function() refresh;

  final String agentId;
  final VoidCallback onClose;

  /// Mounted (true) / unmounted (false): the grid pauses its critters
  /// while the card covers it.
  final ValueChanged<bool>? onVisible;

  /// A back button at the start of the bottom row, for hosts without an
  /// edge swipe (the menu bar app). The desk panel closes cards with its
  /// swipe.
  final bool showBack;

  /// In the menu bar app: no text under 16 design pixels (the card is
  /// shown at 0.61).
  final bool menuBar;

  @override
  State<AgentDetail> createState() => _AgentDetailState();
}

class _AgentDetailState extends State<AgentDetail> {
  /// Prompt the per-prompt UI state (selection, notes) belongs to.
  String? _promptId;
  String? _selected;

  /// A command is in flight (or succeeded and the card is about to close).
  bool _busy = false;

  /// The hat picker is open (tap the critter).
  bool _hats = false;

  /// The pet's own page is open (tap the pet).
  bool _petPage = false;

  /// "stop" on a live agent needs a second tap; this arms it for a few seconds.
  bool _confirmStop = false;
  Timer? _confirmTimer;

  /// "continue on …" armed for its second tap (the account's name).
  String? _confirmHandoff;

  /// The Claude accounts set up on the Mac, fetched when the card opens on
  /// an agent that has one (null until then).
  List<AgentAccount>? _accounts;
  bool _closing = false;

  /// Which control flashes, and how (key = option key, 'focus', 'interrupt',
  /// 'send').
  FlashState _flash = const FlashState();

  /// One-line feedback ("prompt changed", "timed out").
  String? _note;
  Timer? _timer;
  bool _goneScheduled = false;

  /// What the last build showed (frozen while closing).
  (AgentsState, Agent, AgentPrompt?)? _shown;

  bool get _menuBar => widget.menuBar;

  /// In the menu bar (the card at 0.61) no text is under 16 design pixels.
  double _fs(double size) => _menuBar && size < 16 ? 16 : size;

  @override
  void initState() {
    super.initState();
    widget.onVisible?.call(true);
    final a = widget.snapshot.value.state?.byId(widget.agentId);
    if (a?.account != null) {
      unawaited(
        widget.accounts().then((list) {
          if (mounted) setState(() => _accounts = list);
        }),
      );
    }
  }

  @override
  void dispose() {
    _timer?.cancel();
    _confirmTimer?.cancel();
    widget.onVisible?.call(false);
    super.dispose();
  }

  void _syncPrompt(AgentPrompt? p) {
    if (p?.id == _promptId) return;
    _promptId = p?.id;
    _selected = p == null
        ? null
        : (p.options.where((o) => o.primary).firstOrNull ??
                  p.options.firstOrNull)
              ?.key;
    if (!_closing) {
      _note = null;
      _flash = const FlashState();
    }
  }

  /// Runs [action] with the shared busy / flash / note handling; returns its
  /// result (null when another command was still in flight).
  Future<AgentsResult?> _run(
    String key,
    Future<AgentsResult> Function() action, {
    bool closeOnOk = false,
  }) async {
    if (_busy || _closing) return null;
    final asked = _promptId;
    setState(() {
      _busy = true;
      _flash = FlashState(key: key);
      _note = null;
    });
    final r = await action();
    if (!mounted) return r;
    _timer?.cancel();
    switch (r.kind) {
      case AgentsResultKind.ok:
        // A question form's next step already showed up: stay on the card.
        if (closeOnOk && _promptId != asked && _liveQuestion() != null) {
          closeOnOk = false;
        }
        setState(() {
          _flash = FlashState(key: key, flash: PressFlash.sent);
          _closing = closeOnOk;
          _busy = closeOnOk;
        });
        _timer = Timer(
          closeOnOk ? _sentHold : const Duration(milliseconds: 450),
          () {
            if (!mounted) return;
            if (closeOnOk) {
              widget.onClose();
            } else {
              setState(() => _flash = FlashState(key: key));
            }
          },
        );
      case AgentsResultKind.conflict:
        setState(() {
          _busy = false;
          _flash = FlashState(key: key);
          _note = 'prompt changed';
        });
        unawaited(widget.refresh());
      case AgentsResultKind.rejected:
      case AgentsResultKind.failed:
        setState(() {
          _busy = false;
          _flash = FlashState(key: key, flash: PressFlash.error);
          _note = r.message ?? 'failed';
        });
        _timer = Timer(const Duration(milliseconds: 450), () {
          if (mounted) setState(() => _flash = FlashState(key: key));
        });
    }
    return r;
  }

  void _answer(Agent a, AgentPrompt p, String key) =>
      _run(key, () => widget.commands.answer(a.id, p.id, key), closeOnOk: true);

  void _focus(Agent a) => _run('focus', () => widget.commands.focus(a.id));

  void _interrupt(Agent a) =>
      _run('interrupt', () => widget.commands.interrupt(a.id));

  void _resume(Agent a) => _run('resume', () => widget.commands.resume(a.id));

  /// Accounts the agent's conversation could move to (every one but its own).
  List<AgentAccount> _otherAccounts(Agent a) => [
    if (a.canHandoff)
      for (final acc in _accounts ?? const <AgentAccount>[])
        if (acc.name != a.account!.name) acc,
  ];

  /// Continues the conversation in another account, on a second tap.
  Future<void> _handoff(Agent a, AgentAccount to) async {
    if (_confirmHandoff != to.name) {
      _confirmTimer?.cancel();
      setState(() {
        _confirmHandoff = to.name;
        _confirmStop = false;
        _note = null;
      });
      _confirmTimer = Timer(const Duration(seconds: 3), () {
        if (mounted) setState(() => _confirmHandoff = null);
      });
      return;
    }
    _confirmTimer?.cancel();
    _confirmHandoff = null;
    final r = await _run('handoff:${to.name}', () async {
      final r = await widget.commands.handoff(a.id, to.name);
      // Not a prompt answer: a 409/400 here is a plain refusal.
      return r.isOk ? r : AgentsResult(AgentsResultKind.failed, r.message);
    });
    if (mounted && a.external && (r?.isOk ?? false)) {
      setState(() => _note = 'started in ${to.name}');
    }
  }

  /// Exited agents go at once; a live agent is stopped only on a second tap.
  void _dismiss(Agent a) {
    if (a.status != AgentStatus.exited && !a.external && !_confirmStop) {
      _confirmTimer?.cancel();
      setState(() {
        _confirmStop = true;
        _confirmHandoff = null;
      });
      _confirmTimer = Timer(const Duration(seconds: 3), () {
        if (mounted) setState(() => _confirmStop = false);
      });
      return;
    }
    _confirmTimer?.cancel();
    _confirmStop = false;
    _run('dismiss', () => widget.commands.dismiss(a.id), closeOnOk: true);
  }

  Future<void> _setHat(
    Agent a, {
    String? shape,
    String? color,
    bool auto = false,
  }) async {
    final r = await widget.commands.setHat(
      a.id,
      shape: shape,
      color: color,
      auto: auto,
    );
    if (!mounted) return;
    setState(() => _note = r.isOk ? null : (r.message ?? 'failed'));
  }

  /// The id of the question the agent waits on now, if it does. A question
  /// form (several questions, or ticking the answers of a pick-any one) comes
  /// one step at a time, each step a new prompt.
  String? _liveQuestion([AgentsSnapshot? snap]) {
    final a = (snap ?? widget.snapshot.value).state?.byId(widget.agentId);
    final p = a?.status == AgentStatus.waiting ? a?.waiting : null;
    return p?.kind == PromptKind.question ? p!.id : null;
  }

  @override
  Widget build(BuildContext context) {
    return ValueListenableBuilder<AgentsSnapshot>(
      valueListenable: widget.snapshot,
      builder: (context, snap, _) {
        final next = _closing ? _liveQuestion(snap) : null;
        if (next != null && next != _promptId) {
          // The answer opened the form's next step: show it instead of closing.
          _timer?.cancel();
          _closing = false;
          _busy = false;
        }
        // While an answer's "sent" holds, keep showing the prompt it
        // answered: the live state has usually moved on already.
        final frozen = _closing ? _shown : null;
        final state = frozen?.$1 ?? snap.state;
        final a = frozen?.$2 ?? state?.byId(widget.agentId);
        if (state == null || a == null) return _gone();
        if (_hats && a.pet == null) {
          return CardFrame(
            fill: DeckHud.bg,
            child: HatPicker(
              agent: a,
              state: state,
              note: _note,
              menuBar: _menuBar,
              onBack: widget.showBack ? widget.onClose : null,
              onDone: () => setState(() {
                _hats = false;
                _note = null;
              }),
              onSetHat: ({shape, color, auto = false}) =>
                  _setHat(a, shape: shape, color: color, auto: auto),
            ),
          );
        }
        final p = frozen != null
            ? frozen.$3
            : (a.status == AgentStatus.waiting ? a.waiting : null);
        if (frozen == null) {
          _syncPrompt(p);
          _shown = (state, a, p);
        }
        if (_petPage && a.pet != null) {
          return CardFrame(
            fill: DeckHud.bg,
            child: PetView(
              agent: a,
              state: state,
              note: _note,
              menuBar: _menuBar,
              onBack: () => setState(() {
                _petPage = false;
                _note = null;
              }),
              onHatch: () => widget.commands.hatch(a.id),
              onProblem: (m) => setState(() => _note = m),
            ),
          );
        }
        if (p == null) {
          return CardFrame(fill: DeckHud.bg, child: _overview(state, a));
        }
        final (fill, border) = PromptPanel.frameOf(p.kind);
        return CardFrame(
          fill: fill,
          border: border,
          child: PromptPanel(
            agent: a,
            prompt: p,
            head: _head(
              state,
              a,
              orange: p.kind == PromptKind.permission,
              boxed: true,
            ),
            flash: _flash,
            busy: _busy,
            closing: _closing,
            selected: _selected,
            note: _note,
            onBack: widget.showBack ? widget.onClose : null,
            onAnswer: (key) => _answer(a, p, key),
            onSelect: (key) => setState(() {
              _selected = key;
              _note = null;
            }),
            onSend: (key) => _run(
              'send',
              () => widget.commands.answer(a.id, p.id, key),
              closeOnOk: true,
            ),
            onFocus: () => _focus(a),
          ),
        );
      },
    );
  }

  // ---- the head ---------------------------------------------------------------

  /// The mascot, the status chip, the name in a serif and the session's
  /// title; the pet's hearts and level in the corner when it has one.
  Widget _head(
    AgentsState state,
    Agent a, {
    bool orange = false,
    bool boxed = false,
  }) {
    final pet = a.pet;
    final ink = orange ? PageColors.inkOnOrange : DeckHud.ink;
    final t = shortDuration(state.inStatus(a));
    final out = a.needsYou ? null : state.outUntil(a);
    StatusPill chip(String text, Color fill, Color ink, {Color? outline}) =>
        StatusPill(
          text,
          key: const Key('agent-pill'),
          fill: fill,
          ink: ink,
          outline: outline,
          size: _fs(15),
        );
    final status = switch (a.status) {
      // Its machine is out of reach: the away word stands for the status
      // (what it asks is still below).
      _ when !a.reachable => chip(
        '$machineAwayWord · $t',
        PageColors.clear,
        PageColors.muted,
        outline: PageColors.rule,
      ),
      _ when out != null => chip(
        'out · back ${resetText(out)}',
        DeckHud.accent,
        PageColors.inkOnOrange,
      ),
      AgentStatus.running => chip('working · $t', DeckHud.ink, DeckHud.bg),
      AgentStatus.waiting when orange => chip(
        'needs you · $t',
        PageColors.inkOnOrange,
        DeckHud.accent,
      ),
      AgentStatus.waiting => chip(
        'needs you · $t',
        DeckHud.accent,
        PageColors.inkOnOrange,
      ),
      AgentStatus.error => chip(
        'error · $t',
        DeckHud.accent,
        PageColors.inkOnOrange,
      ),
      AgentStatus.idle when a.hungry => chip(
        'hungry · $t',
        DeckHud.accent,
        PageColors.inkOnOrange,
      ),
      AgentStatus.exited => chip(
        a.lost ? 'lost · $t' : 'exited · $t',
        PageColors.clear,
        PageColors.muted,
        outline: PageColors.rule,
      ),
      AgentStatus.starting => chip(
        'starting · $t',
        PageColors.clear,
        PageColors.muted,
        outline: PageColors.rule,
      ),
      AgentStatus.unknown => chip(
        '${a.statusWord} · $t',
        PageColors.clear,
        PageColors.muted,
        outline: PageColors.rule,
      ),
      _ => chip(
        'idle · $t',
        PageColors.clear,
        PageColors.muted,
        outline: PageColors.rule,
      ),
    };
    final session = a.aiTitle.isNotEmpty ? a.aiTitle : a.folder;
    return ConstrainedBox(
      constraints: const BoxConstraints(minHeight: 132),
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          AgentMascot(
            agent: a,
            state: state,
            orange: orange,
            boxed: boxed,
            menuBar: _menuBar,
            // The pet opens its own page; the critter its hat picker (a
            // hat belongs to the working folder: none without one).
            onTap: pet != null
                ? () => setState(() {
                    _petPage = true;
                    _note = null;
                  })
                : a.cwd.isEmpty
                ? null
                : () => setState(() {
                    _hats = true;
                    _note = null;
                  }),
            onHatch: () => widget.commands.hatch(a.id),
            onProblem: (m) => setState(() => _note = m),
          ),
          const SizedBox(width: 22),
          Expanded(
            child: Padding(
              padding: const EdgeInsets.only(top: 2),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  // The status chip, and the pet's level in the corner on
                  // the same row: the name and its session line get the
                  // whole width under them.
                  Row(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      status,
                      const Spacer(),
                      if (pet != null) ...[
                        const SizedBox(width: 16),
                        _meta(pet, orange: orange),
                      ],
                    ],
                  ),
                  const SizedBox(height: 6),
                  FitName(
                    a.title,
                    key: const Key('agent-title'),
                    color: ink,
                    size: 56,
                    smallest: 34,
                  ),
                  const SizedBox(height: 6),
                  Text(
                    session.toLowerCase(),
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: DeckHud.rm(
                      18,
                      orange
                          ? PageColors.inkOnOrange.withValues(alpha: 0.74)
                          : PageColors.muted,
                    ),
                  ),
                ],
              ),
            ),
          ),
        ],
      ),
    );
  }

  /// Hearts, level and its bar (no clock on this page).
  Widget _meta(AgentPet pet, {required bool orange}) {
    final ink = orange ? PageColors.inkOnOrange : DeckHud.ink;
    final fill = orange ? PageColors.inkOnOrange : PageColors.level;
    final track = orange
        ? PageColors.inkOnOrange.withValues(alpha: 0.22)
        : PageColors.track;
    if (pet.isEgg) {
      final pct = pet.nextAt > 0 ? (pet.ate / pet.nextAt).clamp(0.0, 1.0) : 0.0;
      return Padding(
        padding: const EdgeInsets.only(top: 2),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.end,
          children: [
            if (pet.ready)
              StatusPill(
                'ready to hatch',
                fill: PageColors.level,
                ink: PageColors.inkOnOrange,
                size: _fs(15),
              )
            else ...[
              Text(
                'EGG · ${(pct * 100).floor()}%',
                key: const Key('agent-pet-level'),
                style: DeckHud.rm(20, ink, weight: 700, spacing: 1.2),
              ),
              const SizedBox(height: 7),
              LevelBar(pct, width: 150, height: 6, fill: fill, track: track),
            ],
          ],
        ),
      );
    }
    return Padding(
      padding: const EdgeInsets.only(top: 2),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.end,
        children: [
          Row(
            mainAxisSize: MainAxisSize.min,
            children: [
              Semantics(
                label: '${pet.hearts} of $petMaxHearts hearts',
                child: PetHearts(hearts: pet.hearts, size: 3, onOrange: orange),
              ),
              const SizedBox(width: 12),
              Text(
                'LV ${pet.level}',
                key: const Key('agent-pet-level'),
                style: DeckHud.rm(20, ink, weight: 700, spacing: 1.2),
              ),
            ],
          ),
          const SizedBox(height: 7),
          LevelBar(
            pet.progress,
            width: 150,
            height: 6,
            fill: fill,
            track: track,
          ),
        ],
      ),
    );
  }

  // ---- the overview -----------------------------------------------------------

  Widget _overview(AgentsState state, Agent a) {
    final running = a.status == AgentStatus.running;
    final exited = a.status == AgentStatus.exited;
    final focusFlash = _flash.colors('focus', onAccent: false);
    final intFlash = _flash.colors('interrupt', onAccent: false);
    final rmFlash = _flash.colors('dismiss', onAccent: false);
    final resumeFlash = _flash.colors('resume', onAccent: false);
    final account = _account(a);
    final others = _otherAccounts(a);
    final tool = switch (a.tool) {
      'claude' => 'claude code',
      '' => '',
      _ => a.tool,
    };
    final where = [
      // Another machine's agent: where it runs first (its letter before).
      if (a.remote) a.machine,
      tool,
      if (a.modelLabel != a.tool) a.modelLabel,
      tildePath(a.cwd),
      a.branch,
    ].where((s) => s.isNotEmpty).join(' · ');
    // Finished or ended: what it answered; else what it was asked.
    final answer = a.showsAnswer;
    final lastLabel = answer ? 'last answer' : 'last prompt';
    final ago = state.agoText(answer ? a.lastAnswerAt : a.lastActive);
    final subs = running ? a.subagents : const <AgentSubagent>[];
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        _head(state, a),
        const SizedBox(height: 22),
        if (running) ..._now(a, subs) else _status(state, a, account),
        const SizedBox(height: 22),
        // A working agent's account sits at the end of this row, so the
        // "doing now" block keeps its shape.
        if (running && account != null)
          Row(
            children: [
              Expanded(child: Eyebrow(lastLabel, PageColors.muted, tail: ago)),
              const SizedBox(width: 16),
              _accountName(a, 16),
            ],
          )
        else
          Eyebrow(lastLabel, PageColors.muted, tail: ago),
        const SizedBox(height: 8),
        // Up to five lines of it, as many as fit.
        Expanded(
          child: LayoutBuilder(
            builder: (context, box) {
              final lines = (box.maxHeight / (20 * 1.45)).floor().clamp(
                0,
                subs.isNotEmpty ? 3 : 5,
              );
              if (lines == 0) return const SizedBox.shrink();
              return Text(
                answer
                    ? a.lastAnswer
                    : a.lastPrompt.isEmpty
                    ? '-'
                    : readablePrompt(a.lastPrompt),
                key: Key(answer ? 'agent-last-answer' : 'agent-last-prompt'),
                maxLines: lines,
                overflow: TextOverflow.ellipsis,
                style: DeckHud.rm(20, PageColors.text).copyWith(height: 1.45),
              );
            },
          ),
        ),
        const SizedBox(height: 14),
        // One row: its account's week, the context at the end (the
        // tile's ring shows it too). Without limits, the context bar.
        if (state.limitsOf(a) case final l?) ...[
          UsageContextRow(
            limits: l,
            context: a.contextWindow > 0 ? '${a.contextPercent}%' : '--',
            size: _fs(15),
          ),
          if (!a.needsYou && state.outUntil(a) != null) ...[
            const SizedBox(height: 8),
            UsageOutLine(
              until: state.outUntil(a)!,
              // The line over the buttons can move it there: the first
              // other account that isn't out itself, else it waits.
              moveTo: others
                  .where((o) => !state.accountOut(a.tool, o.name))
                  .firstOrNull
                  ?.name,
              size: _fs(15),
            ),
          ],
        ] else
          Row(
            key: const Key('agent-context'),
            children: [
              Eyebrow('context', PageColors.muted),
              const SizedBox(width: 14),
              Expanded(
                child: SegmentBar(a.contextWindow > 0 ? a.contextFraction : 0),
              ),
              const SizedBox(width: 14),
              Text(
                a.contextWindow > 0 ? '${a.contextPercent}%' : '--',
                style: DeckHud.rm(18, DeckHud.ink, weight: 700),
              ),
            ],
          ),
        const SizedBox(height: 12),
        Row(
          children: [
            if (_note == null && a.remote) ...[
              MachineLetter(
                key: const Key('agent-machine'),
                name: a.machine,
                color: machineColorIndex(a.machineColor),
                off: !a.reachable,
                size: 16,
              ),
              const SizedBox(width: 8),
            ],
            Expanded(
              child: Text(
                _note ?? where,
                key: _note == null ? null : const Key('agent-note'),
                maxLines: 1,
                overflow: TextOverflow.ellipsis,
                style: DeckHud.rm(
                  16,
                  _note == null ? DeckHud.dim : DeckHud.accent,
                ),
              ),
            ),
            // The machine it runs on: this one's name, or (another
            // machine's agent) that one's, at the start of the line.
            if (!_menuBar && !a.remote) ...[
              const SizedBox(width: 16),
              Text(state.server.name, style: DeckHud.rm(16, DeckHud.dim)),
            ],
          ],
        ),
        // Another Claude account (when this one runs out of usage).
        if (others.isNotEmpty) ...[
          const SizedBox(height: 12),
          _handoffLine(a, others),
        ],
        const SizedBox(height: 16),
        Row(
          children: [
            if (widget.showBack) ...[
              CardBackButton(
                onTap: widget.onClose,
                ink: DeckHud.ink,
                outline: PageColors.rule,
                pressedFill: DeckHud.ink,
                pressedInk: DeckHud.bg,
                square: true,
                size: 64,
              ),
              const SizedBox(width: 14),
            ],
            if (!exited)
              Expanded(
                child: AgentButton(
                  key: const Key('agent-focus'),
                  square: true,
                  height: 64,
                  fontSize: 18,
                  // Another machine's agent: its terminal is there.
                  label: a.remote
                      ? 'terminal on ${a.machine}'
                      : _flash.sent('focus')
                      ? 'opened'
                      : openLabel(a),
                  onTap: _busy || a.remote ? null : () => _focus(a),
                  fill: a.remote
                      ? PageColors.clear
                      : focusFlash?.$1 ?? DeckHud.ink,
                  ink: a.remote
                      ? PageColors.muted
                      : focusFlash?.$2 ?? DeckHud.bg,
                  outline: a.remote
                      ? PageColors.rule
                      : focusFlash?.$1 ?? DeckHud.ink,
                  pressedFill: DeckHud.accent,
                  pressedInk: DeckHud.bg,
                ),
              ),
            if (running && (!a.external || a.inApp)) ...[
              const SizedBox(width: 14),
              SizedBox(
                width: 200,
                child: AgentButton(
                  key: const Key('agent-interrupt'),
                  square: true,
                  height: 64,
                  fontSize: 18,
                  label: _flash.sent('interrupt') ? 'sent' : 'interrupt',
                  onTap: _busy ? null : () => _interrupt(a),
                  fill: intFlash?.$1 ?? PageColors.clear,
                  ink: intFlash?.$2 ?? DeckHud.ink,
                  outline: intFlash?.$1 ?? PageColors.rule,
                  pressedFill: DeckHud.ink,
                  pressedInk: DeckHud.bg,
                ),
              ),
            ] else if (exited && a.resumable) ...[
              Expanded(
                child: AgentButton(
                  key: const Key('agent-resume'),
                  square: true,
                  height: 64,
                  fontSize: 18,
                  label: _flash.sent('resume') ? 'resuming' : 'resume',
                  onTap: _busy ? null : () => _resume(a),
                  fill: resumeFlash?.$1 ?? DeckHud.ink,
                  ink: resumeFlash?.$2 ?? DeckHud.bg,
                  outline: resumeFlash?.$1 ?? DeckHud.ink,
                  pressedFill: DeckHud.accent,
                  pressedInk: DeckHud.bg,
                ),
              ),
              const SizedBox(width: 14),
              SizedBox(width: 200, child: _removeButton(a, rmFlash)),
            ] else if (exited)
              Expanded(child: _removeButton(a, rmFlash))
            else ...[
              const SizedBox(width: 14),
              SizedBox(width: 200, child: _removeButton(a, rmFlash)),
            ],
          ],
        ),
      ],
    );
  }

  /// "Doing now · bash", a dark command box with "$ the command", and its
  /// subagents under it.
  List<Widget> _now(Agent a, List<AgentSubagent> subs) {
    var act = a.activity;
    // Only its subagents work (the service says so in the activity): no
    // command to show, just them.
    final subsOnly =
        act != null && RegExp(r'^\d+ subagents? working$').hasMatch(act.detail);
    if (subsOnly) act = null;
    return [
      Row(
        children: [
          Expanded(
            child: Eyebrow(
              'doing now',
              PageColors.muted,
              tail: subsOnly
                  ? 'subagents'
                  : act == null
                  ? 'thinking'
                  : act.tool,
              key: const Key('agent-doing'),
            ),
          ),
          if (subs.isNotEmpty)
            Eyebrow(
              subagentCount(subs.length),
              PageColors.muted,
              key: const Key('agent-subagent-count'),
            ),
        ],
      ),
      const SizedBox(height: 10),
      Container(
        key: const Key('agent-command'),
        color: DeckHud.panel,
        padding: const EdgeInsets.symmetric(horizontal: 18, vertical: 14),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Text.rich(
              TextSpan(
                children: [
                  if (act != null)
                    const TextSpan(
                      text: r'$ ',
                      style: TextStyle(color: PageColors.orange2),
                    ),
                  TextSpan(
                    text: subsOnly
                        ? a.activity!.detail
                        : act == null
                        ? 'thinking'
                        : (act.detail.isNotEmpty
                              ? act.detail
                              : toolVerb(act.tool)),
                  ),
                ],
              ),
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              style: DeckHud.rm(
                21,
                DeckHud.ink,
                weight: 500,
              ).copyWith(height: 28 / 21),
            ),
            // Two of them at most: the count is on the right, and the last
            // prompt keeps its room.
            if (subs.isNotEmpty) SubagentRows(subagents: subs),
          ],
        ),
      ),
    ];
  }

  /// "Status" and how it is: finished, and whether anybody has looked.
  Widget _status(AgentsState state, Agent a, Widget? account) {
    final t = shortDuration(state.inStatus(a));
    final (String main, String rest, Color color) = switch (a.status) {
      AgentStatus.error => (a.errorMessage ?? 'error', '', DeckHud.accent),
      AgentStatus.starting => (
        'starting ${a.tool.isEmpty ? 'the agent' : a.tool}',
        '',
        DeckHud.ink,
      ),
      AgentStatus.exited when a.lost => (
        'lost with tmux $t ago',
        '',
        DeckHud.ink,
      ),
      AgentStatus.exited => (
        'ended $t ago',
        a.resumable ? 'it can resume' : '',
        DeckHud.ink,
      ),
      _ => (
        'finished $t ago',
        a.hungry ? 'nobody has looked yet' : '',
        DeckHud.ink,
      ),
    };
    final status = Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Eyebrow('status', PageColors.muted),
        const SizedBox(height: 8),
        Text.rich(
          TextSpan(
            children: [
              TextSpan(text: main),
              if (rest.isNotEmpty)
                TextSpan(
                  text: ' · $rest',
                  style: const TextStyle(color: PageColors.muted),
                ),
            ],
          ),
          key: const Key('agent-status'),
          maxLines: account == null ? 2 : 1,
          overflow: TextOverflow.ellipsis,
          style: DeckHud.rm(22, color, weight: 500).copyWith(height: 30 / 22),
        ),
      ],
    );
    if (account == null) return status;
    // The status keeps left and gives way first; the account sits right.
    return Row(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Expanded(child: status),
        const SizedBox(width: 28),
        account,
      ],
    );
  }

  /// Which Claude account it runs in, when there is more than one: a label
  /// and the name after a square in the account's colour.
  Widget? _account(Agent a) {
    if (a.account == null || (_accounts?.length ?? 0) < 2) return null;
    return Column(
      key: const Key('agent-account'),
      crossAxisAlignment: CrossAxisAlignment.end,
      children: [
        Eyebrow('account', PageColors.muted),
        const SizedBox(height: 8),
        _accountName(a, 22),
      ],
    );
  }

  /// "■ personal": a square in the account's colour, then its name.
  Widget _accountName(Agent a, double size) {
    final acc = a.account!;
    return Row(
      key: const Key('agent-account-name'),
      mainAxisSize: MainAxisSize.min,
      children: [
        Container(width: 10, height: 10, color: hatColor(acc.color).$1),
        const SizedBox(width: 10),
        ConstrainedBox(
          constraints: const BoxConstraints(maxWidth: 200),
          child: Text(
            acc.name,
            maxLines: 1,
            overflow: TextOverflow.ellipsis,
            style: DeckHud.rm(
              size,
              DeckHud.ink,
              weight: 500,
            ).copyWith(height: size >= 22 ? 30 / 22 : 1.25),
          ),
        ),
      ],
    );
  }

  /// One line over the buttons: what continuing elsewhere does, and a
  /// "continue on …" button per other account (a second tap does it).
  Widget _handoffLine(Agent a, List<AgentAccount> others) {
    final armed = others.where((x) => x.name == _confirmHandoff).firstOrNull;
    return Row(
      key: const Key('agent-handoff'),
      children: [
        Expanded(
          child: Text(
            handoffNote(a, (armed ?? others.first).name),
            key: const Key('agent-handoff-note'),
            maxLines: 1,
            overflow: TextOverflow.ellipsis,
            style: DeckHud.rm(
              _fs(14),
              armed == null ? PageColors.muted : DeckHud.accent,
            ),
          ),
        ),
        for (final to in others) ...[
          const SizedBox(width: 14),
          _handoffButton(a, to),
        ],
      ],
    );
  }

  Widget _handoffButton(Agent a, AgentAccount to) {
    final key = 'handoff:${to.name}';
    final colors = _flash.colors(key, onAccent: false);
    final armed = _confirmHandoff == to.name;
    return AgentButton(
      key: Key('agent-handoff-${to.name}'),
      label: _flash.sent(key)
          ? (a.external ? 'started' : 'continuing')
          : armed
          ? 'tap again'
          : 'continue on ${to.name}',
      onTap: _busy ? null : () => _handoff(a, to),
      fill: colors?.$1 ?? (armed ? DeckHud.accent : PageColors.clear),
      ink: colors?.$2 ?? (armed ? DeckHud.bg : DeckHud.ink),
      outline: colors?.$1 ?? (armed ? DeckHud.accent : PageColors.rule),
      pressedFill: DeckHud.accent,
      pressedInk: DeckHud.bg,
      height: 40,
      fontSize: _fs(13),
      square: true,
    );
  }

  Widget _removeButton(Agent a, (Color, Color)? flash) {
    final exited = a.status == AgentStatus.exited;
    final armed = _confirmStop && !exited;
    return AgentButton(
      key: const Key('agent-remove'),
      label: _flash.sent('dismiss')
          ? 'removed'
          : a.codexThread || a.inApp
          ? 'hide'
          : a.watched
          ? 'remove from deck'
          : exited
          ? 'remove'
          : armed
          ? 'tap again to stop'
          : 'stop',
      onTap: _busy ? null : () => _dismiss(a),
      fill: flash?.$1 ?? (armed ? DeckHud.accent : PageColors.clear),
      ink: flash?.$2 ?? (armed ? DeckHud.bg : DeckHud.ink),
      outline: flash?.$1 ?? (armed ? DeckHud.accent : PageColors.rule),
      pressedFill: DeckHud.accent,
      pressedInk: DeckHud.bg,
      square: true,
      height: 64,
      fontSize: 18,
    );
  }

  // ---- agent gone -------------------------------------------------------------

  Widget _gone() {
    if (!_goneScheduled) {
      _goneScheduled = true;
      _timer?.cancel();
      _timer = Timer(const Duration(milliseconds: 1500), () {
        if (mounted) widget.onClose();
      });
    }
    return CardFrame(
      fill: DeckHud.bg,
      child: Center(
        child: Column(
          mainAxisSize: MainAxisSize.min,
          children: [
            const CritterSprite(
              pose: CritterPose.exited,
              width: 92,
              body: DeckHud.dim,
              cut: DeckHud.bg,
            ),
            const SizedBox(height: 22),
            FitName('agent gone', color: DeckHud.ink, size: 44, smallest: 34),
            const SizedBox(height: 10),
            Text('it left the fleet', style: DeckHud.rm(18, PageColors.muted)),
          ],
        ),
      ),
    );
  }
}
