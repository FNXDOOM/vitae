import 'dart:js_interop';

@JS('navigator.locks.request')
external JSPromise<JSAny?> _request(JSString name, JSFunction callback);

// Different tabs share secure storage but have separate Dart queues. Hold the
// origin lock for a single storage transaction, never across an HTTP request.
Future<T> withDocumentLock<T>(Future<T> Function() action) async {
  late T result;
  Future<JSAny?> run() async {
    result = await action();
    return null;
  }

  await _request(
    'vitae.document.attempts.v1'.toJS,
    ((JSAny? _) => run().toJS).toJS,
  ).toDart;
  return result;
}
