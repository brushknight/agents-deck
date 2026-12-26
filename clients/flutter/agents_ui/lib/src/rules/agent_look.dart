/// What colour and state an agent's tile and critter show, by its status:
/// a pure rule on the model, no widgets.
library;

import 'package:flutter/painting.dart';

import '../data/model/agent.dart';
import '../tokens/deck_hud.dart';
import '../tokens/deck_tokens.dart';

/// Corner-chip colour per agent tool (the only non-palette colours in the
/// app, as small as the deck's configured tile chips).
Color agentToolColor(String tool) => switch (tool) {
  'claude' => DeckTokens.toolClaude,
  'codex' => DeckTokens.toolCodex,
  'gemini' => DeckTokens.toolGemini,
  _ => DeckHud.dim,
};

/// Empty grid slot (the deck's barely-there frame, a touch lifted).
const agentsEmptyFill = DeckTokens.emptyFill;
const agentsEmptyOutline = DeckTokens.line;

/// Focused tile fills: a step lighter than [DeckHud.panel] / [DeckHud.accent].
const agentsFocusedFill = DeckTokens.focusFill;
const agentsFocusedAccent = DeckTokens.focusOrange;

/// Context ring tracks (the unfilled part of the border).
const agentsRingTrack = DeckTokens.ringTrack;
const agentsRingTrackOnAccent = DeckTokens.ringTrackOnOrange;

/// Question option rows: resting outline, and the sub-line on a selected
/// (ink) row.
const agentsRowOutline = DeckTokens.ringTrack;
const agentsRowSubOnInk = DeckTokens.rule;

/// How a status paints its grid tile and critter.
class AgentLook {
  const AgentLook({
    required this.fill,
    required this.body,
    required this.label,
    required this.meta,
    required this.chip,
    this.border,
    this.borderWidth = 0,
    this.bubble,
    this.ring = DeckHud.accent,
    this.ringTrack = agentsRingTrack,
    this.stripes = false,
    this.gone = false,
  });

  final Color fill;
  final Color body;
  final Color label;
  final Color meta;
  final Color chip;
  final Color? border;
  final double borderWidth;

  /// Critter bubble colour when it differs from the body (error "!").
  final Color? bubble;

  /// Context ring around the tile: filled part and the faint full track.
  final Color ring;
  final Color ringTrack;

  /// Sliding orange zebra stripes behind the critter (hungry: review me).
  final bool stripes;

  /// Its machine is out of reach (multi-machine): grey, a dashed edge, no
  /// context ring; it shows its last known state.
  final bool gone;

  /// A tile whose machine is out of reach, whatever its status.
  static const away = AgentLook(
    fill: DeckHud.panel,
    body: DeckTokens.rule,
    label: DeckHud.dim,
    meta: DeckHud.dim,
    chip: DeckTokens.rule,
    border: DeckTokens.edge,
    borderWidth: 1,
    gone: true,
  );

  static AgentLook of(Agent a) {
    if (!a.reachable) return away;
    final tool = agentToolColor(a.tool);
    final look = switch (a.status) {
      AgentStatus.waiting => const AgentLook(
        fill: DeckHud.accent,
        body: DeckHud.bg,
        label: DeckHud.bg,
        meta: DeckHud.bg,
        chip: DeckHud.bg,
        ring: DeckHud.bg,
        ringTrack: agentsRingTrackOnAccent,
      ),
      // Orange means "working"; an error is an ink critter with an accent "!".
      AgentStatus.error => AgentLook(
        fill: DeckHud.panel,
        body: DeckHud.ink,
        bubble: DeckHud.accent,
        label: DeckHud.ink,
        meta: DeckHud.accent,
        chip: tool,
      ),
      AgentStatus.running => AgentLook(
        fill: DeckHud.panel,
        body: DeckHud.accent,
        label: DeckHud.ink,
        meta: DeckHud.dim,
        chip: tool,
      ),
      AgentStatus.starting => AgentLook(
        fill: DeckHud.panel,
        body: DeckHud.dim,
        label: DeckHud.ink,
        meta: DeckHud.dim,
        chip: tool,
      ),
      AgentStatus.idle when a.hungry => AgentLook(
        fill: DeckHud.panel,
        body: DeckHud.accent,
        label: DeckHud.ink,
        meta: DeckHud.accent,
        chip: tool,
        stripes: true,
      ),
      AgentStatus.idle ||
      AgentStatus.exited ||
      AgentStatus.unknown => AgentLook(
        fill: DeckHud.panel,
        body: DeckHud.dim,
        label: DeckHud.dim,
        meta: DeckHud.dim,
        chip: tool,
      ),
    };
    if (!a.focused) return look;
    // The agent whose terminal is in front on the Mac: a lifted fill.
    return AgentLook(
      fill: look.fill == DeckHud.accent
          ? agentsFocusedAccent
          : agentsFocusedFill,
      body: look.body,
      label: look.label,
      meta: look.meta,
      chip: look.chip,
      bubble: look.bubble,
      ring: look.ring,
      ringTrack: look.ringTrack,
      stripes: look.stripes,
    );
  }
}
