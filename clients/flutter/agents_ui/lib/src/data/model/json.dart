/// Defensive JSON reads for the model: a missing or mistyped field degrades
/// to an empty value, it never throws. Not part of the public library.
library;

String jsonStr(Object? v) => v is String ? v : '';
int jsonInt(Object? v) => v is num ? v.toInt() : 0;
double jsonDouble(Object? v) => v is num ? v.toDouble() : 0;
DateTime? jsonTime(Object? v) => v is String ? DateTime.tryParse(v) : null;
Map<String, dynamic>? jsonMap(Object? v) =>
    v is Map ? v.cast<String, dynamic>() : null;
