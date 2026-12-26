// The deck's colours as its art paints them, for the pieces that set a
// colour from a script (element.style): a tile's corner, a face's body and
// cut. The stylesheets have the same colours as tokens (tokens/tokens.css).

export const ORANGE = '#FF4D00'; // a critter's body; --orange
export const TERM = '#0A0A0A'; // near-black: an asking tile's corner, a face's cut; --term
export const PANEL = '#141412'; // a critter's cut on the dark page; --panel
export const DIM = '#7A776F'; // an idle critter; --dim
export const GROUND = '#1A1A18'; // a critter's cut on the page's ground; --ground
export const INK = '#E8E4DC'; // a tile's corner with no tool colour; --ink
export const BLACK = '#000';

// A machine's colour, by the number the service gives it (machineColor,
// color: docs/protocol.md, Machines): the same on every machine and screen.
export const MACHINE_COLORS = ['#4FB3A6', '#E8B94A', '#8FA8E8', '#D97BA6', '#9BC46B', '#C98B6B', '#B48FE0', '#E07A5F'];

// A tile's corner and a usage row's square: the tool's colour, when the
// agent has no Claude account with a colour of its own.
export const TOOL_COLORS = { claude: '#C98B6B', codex: '#4FB3A6' };
