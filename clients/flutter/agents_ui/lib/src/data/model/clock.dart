/// The clock behind every time the deck shows: the clock in an agent's card,
/// "resets thu 09:00", "38m ago". The app never changes it; tests pin it so
/// goldens come out the same whenever they run.
DateTime Function() deckNow = DateTime.now;
