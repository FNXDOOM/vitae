// Native callers already share the in-process attempt queue.
Future<T> withDocumentLock<T>(Future<T> Function() action) => action();
