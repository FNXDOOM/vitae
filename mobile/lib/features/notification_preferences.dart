import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import '../data/live_api.dart';

const _channelTypeLabels = {
  'EMAIL': 'Email',
  'WEBHOOK': 'Webhook',
  'NTFY': 'ntfy',
};

final _revisionPattern = RegExp(r'^[a-f0-9]{64}$');
final _eventKeyPattern = RegExp(r'^[A-Za-z0-9_.:-]{1,100}$');

bool _hasControl(String text) =>
    text.runes.any((rune) => rune < 0x20 || (rune >= 0x7f && rune <= 0x9f));

bool _validId(String value) =>
    value.isNotEmpty &&
    value.length <= 100 &&
    value == value.trim() &&
    !_hasControl(value);

bool _validName(String value) =>
    value.trim().isNotEmpty && value.length <= 60 && !_hasControl(value);

bool _validType(String value) => _channelTypeLabels.containsKey(value);

bool _validEventKey(String value) => _eventKeyPattern.hasMatch(value);

bool _validLabel(String value) =>
    value.trim().isNotEmpty && value.length <= 200 && !_hasControl(value);

bool _validHint(String value) => value.length <= 500 && !_hasControl(value);

class _EventOption {
  const _EventOption({
    required this.key,
    required this.label,
    required this.hint,
  });

  final String key;
  final String label;
  final String hint;
}

class _Channel {
  const _Channel({
    required this.id,
    required this.name,
    required this.type,
    required this.revision,
    required this.paused,
    required this.failures,
    required this.onlyNew,
    required this.events,
  });

  final String id;
  final String name;
  final String type;
  final String revision;
  final bool paused;
  final int failures;
  final bool onlyNew;
  final Map<String, bool> events;
}

class _NotificationPreferences {
  const _NotificationPreferences(this.channels, this.events);

  final List<_Channel> channels;
  final List<_EventOption> events;

  static _NotificationPreferences fromJson(Json raw) {
    if (raw.length != 2 ||
        !raw.containsKey('channels') ||
        !raw.containsKey('events')) {
      throw const FormatException('Invalid notification preferences.');
    }
    final channelsRaw = raw['channels'];
    final eventsRaw = raw['events'];
    if (channelsRaw is! List ||
        channelsRaw.length > 500 ||
        eventsRaw is! List) {
      throw const FormatException('Invalid notification preferences.');
    }
    final events = <_EventOption>[];
    final eventKeys = <String>{};
    for (final row in eventsRaw) {
      if (row is! Json ||
          row.length != 3 ||
          !row.containsKey('key') ||
          !row.containsKey('label') ||
          !row.containsKey('hint')) {
        throw const FormatException('Invalid notification preferences.');
      }
      final key = row['key'];
      final label = row['label'];
      final hint = row['hint'];
      if (key is! String ||
          !_validEventKey(key) ||
          !eventKeys.add(key) ||
          label is! String ||
          !_validLabel(label) ||
          hint is! String ||
          !_validHint(hint)) {
        throw const FormatException('Invalid notification preferences.');
      }
      events.add(_EventOption(key: key, label: label, hint: hint));
    }
    final channels = <_Channel>[];
    final channelIds = <String>{};
    for (final row in channelsRaw) {
      if (row is! Json ||
          row.length != 8 ||
          !row.containsKey('id') ||
          !row.containsKey('name') ||
          !row.containsKey('type') ||
          !row.containsKey('revision') ||
          !row.containsKey('paused') ||
          !row.containsKey('failures') ||
          !row.containsKey('onlyNew') ||
          !row.containsKey('events')) {
        throw const FormatException('Invalid notification preferences.');
      }
      final id = row['id'];
      final name = row['name'];
      final type = row['type'];
      final revision = row['revision'];
      final paused = row['paused'];
      final failures = row['failures'];
      final onlyNew = row['onlyNew'];
      final eventsRaw = row['events'];
      if (id is! String ||
          !_validId(id) ||
          !channelIds.add(id) ||
          name is! String ||
          !_validName(name) ||
          type is! String ||
          !_validType(type) ||
          revision is! String ||
          !_revisionPattern.hasMatch(revision) ||
          paused is! bool ||
          failures is! int ||
          failures < 0 ||
          onlyNew is! bool ||
          eventsRaw is! Json ||
          eventsRaw.length != eventKeys.length) {
        throw const FormatException('Invalid notification preferences.');
      }
      final channelEvents = <String, bool>{};
      for (final entry in eventsRaw.entries) {
        if (!eventKeys.contains(entry.key) || entry.value is! bool) {
          throw const FormatException('Invalid notification preferences.');
        }
        channelEvents[entry.key] = entry.value as bool;
      }
      channels.add(
        _Channel(
          id: id,
          name: name,
          type: type,
          revision: revision,
          paused: paused,
          failures: failures,
          onlyNew: onlyNew,
          events: Map.unmodifiable(channelEvents),
        ),
      );
    }
    return _NotificationPreferences(
      List.unmodifiable(channels),
      List.unmodifiable(events),
    );
  }
}

typedef _Request = ({Json body, String key, String notice, bool rotate});

class NotificationPreferencesScreen extends StatefulWidget {
  const NotificationPreferencesScreen({
    super.key,
    required this.api,
    required this.device,
    this.webhookKeys = false,
  });

  final LiveApi api;
  final Device device;
  final bool webhookKeys;

  @override
  State<NotificationPreferencesScreen> createState() =>
      _NotificationPreferencesScreenState();
}

class _NotificationPreferencesScreenState
    extends State<NotificationPreferencesScreen> {
  _NotificationPreferences? _data;
  _Request? _pending;
  String? _problem;
  String? _notice;
  bool _busy = false;
  bool _keyBusy = false;
  bool _stale = false;
  int _epoch = 0;
  final _scroll = ScrollController();

  @override
  void dispose() {
    _scroll.dispose();
    super.dispose();
  }

  bool get _editable =>
      widget.device.browser &&
      _data != null &&
      !_busy &&
      !_keyBusy &&
      !_stale &&
      _pending == null;

  bool _offersKeys(_Channel channel) =>
      widget.webhookKeys && channel.type == 'WEBHOOK';

  @override
  void initState() {
    super.initState();
    if (widget.device.browser) {
      _load();
    } else {
      _problem =
          'Notification preferences are available only in the signed-in web app.';
    }
  }

  Future<void> _load({bool keepNotice = false}) async {
    if (_busy || _pending != null || !widget.device.browser) return;
    _epoch += 1;
    if (_scroll.hasClients) _scroll.jumpTo(0);
    setState(() {
      _busy = true;
      _problem = null;
      if (!keepNotice) _notice = null;
    });
    try {
      final fresh = _NotificationPreferences.fromJson(
        await widget.api.notificationPreferences(widget.device),
      );
      if (!mounted) return;
      setState(() {
        _data = fresh;
        _stale = false;
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _stale = true;
        _problem = e is LiveError
            ? e.message
            : 'Could not load notification preferences. Check the connection and try again.';
      });
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  Future<void> _askEvent(_Channel channel, _EventOption event) async {
    final current = _data;
    if (!_editable || current == null) return;
    final on = !(channel.events[event.key] ?? false);
    final confirmed = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        scrollable: true,
        title: Text('Turn ${on ? 'on' : 'off'} "${event.label}"?'),
        content: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Text(
              on
                  ? 'Subscribe "${channel.name}" to "${event.label}".'
                  : 'Unsubscribe "${channel.name}" from "${event.label}". Queued messages stay in place.',
              key: const ValueKey('notification-confirm-effect'),
            ),
            const SizedBox(height: 12),
            const Text(
              'This applies to all profiles.',
              key: ValueKey('notification-confirm-scope'),
            ),
          ],
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(ctx, false),
            child: const Text('Cancel'),
          ),
          FilledButton(
            key: const ValueKey('notification-confirm'),
            onPressed: () => Navigator.pop(ctx, true),
            child: Text(
              on ? 'Turn on for all profiles' : 'Turn off for all profiles',
            ),
          ),
        ],
      ),
    );
    if (!mounted ||
        confirmed != true ||
        _busy ||
        _stale ||
        _pending != null ||
        _data != current) {
      return;
    }
    final request = (
      body: <String, dynamic>{
        'id': channel.id,
        'revision': channel.revision,
        'confirm': true,
        'action': 'event',
        'event': event.key,
        'on': on,
      },
      key: draftKey(),
      notice: on
          ? 'Saved for all profiles: "${event.label}" is on for "${channel.name}".'
          : 'Saved for all profiles: "${event.label}" is off for "${channel.name}".',
      rotate: false,
    );
    setState(() {
      _pending = request;
      _notice = null;
      _problem = null;
    });
    await _send(request);
  }

  Future<void> _askOnlyNew(_Channel channel) async {
    final current = _data;
    if (!_editable || current == null) return;
    final value = !channel.onlyNew;
    final confirmed = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        scrollable: true,
        title: Text(value ? 'Only send something new?' : 'Send every run?'),
        content: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Text(
              value
                  ? 'Skip agent run alerts for "${channel.name}" if there are no new postings or failures.'
                  : 'Include runs without new postings or failures in agent run alerts for "${channel.name}".',
              key: const ValueKey('notification-confirm-effect'),
            ),
            const SizedBox(height: 12),
            const Text(
              'This applies to all profiles.',
              key: ValueKey('notification-confirm-scope'),
            ),
          ],
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(ctx, false),
            child: const Text('Cancel'),
          ),
          FilledButton(
            key: const ValueKey('notification-confirm'),
            onPressed: () => Navigator.pop(ctx, true),
            child: Text(
              value ? 'Turn on for all profiles' : 'Turn off for all profiles',
            ),
          ),
        ],
      ),
    );
    if (!mounted ||
        confirmed != true ||
        _busy ||
        _stale ||
        _pending != null ||
        _data != current) {
      return;
    }
    final request = (
      body: <String, dynamic>{
        'id': channel.id,
        'revision': channel.revision,
        'confirm': true,
        'action': 'onlyNew',
        'onlyNew': value,
      },
      key: draftKey(),
      notice: value
          ? 'Agent run filter enabled for "${channel.name}" across all profiles.'
          : 'Agent run filter disabled for "${channel.name}" across all profiles.',
      rotate: false,
    );
    setState(() {
      _pending = request;
      _notice = null;
      _problem = null;
    });
    await _send(request);
  }

  Future<void> _askResume(_Channel channel) async {
    final current = _data;
    if (!_editable || current == null || !channel.paused) return;
    final failures = channel.failures;
    final confirmed = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        scrollable: true,
        title: Text('Resume "${channel.name}"?'),
        content: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Text(
              'Resuming "${channel.name}" resets its failure count to zero and may allow queued deliveries to be sent.',
              key: const ValueKey('notification-confirm-effect'),
            ),
            const SizedBox(height: 8),
            Text(
              'Failed deliveries in a row: $failures.',
              key: const ValueKey('notification-confirm-failures'),
            ),
            const SizedBox(height: 12),
            const Text(
              'This applies to all profiles.',
              key: ValueKey('notification-confirm-scope'),
            ),
          ],
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(ctx, false),
            child: const Text('Cancel'),
          ),
          FilledButton(
            key: const ValueKey('notification-confirm'),
            onPressed: () => Navigator.pop(ctx, true),
            child: const Text('Resume for all profiles'),
          ),
        ],
      ),
    );
    if (!mounted ||
        confirmed != true ||
        _busy ||
        _stale ||
        _pending != null ||
        _data != current) {
      return;
    }
    final request = (
      body: <String, dynamic>{
        'id': channel.id,
        'revision': channel.revision,
        'confirm': true,
        'action': 'resume',
      },
      key: draftKey(),
      notice:
          'Resumed "${channel.name}" for all profiles. Failures reset to zero.',
      rotate: false,
    );
    setState(() {
      _pending = request;
      _notice = null;
      _problem = null;
    });
    await _send(request);
  }

  Future<void> _copySigningKey(_Channel channel) async {
    final current = _data;
    if (!_editable || current == null || !_offersKeys(channel)) return;
    final confirmed = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        scrollable: true,
        title: Text('Copy signing key for "${channel.name}"?'),
        content: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Text(
              'Fetch the current signing key for "${channel.name}" so you can copy it? The key will not be shown on screen.',
              key: const ValueKey('notification-confirm-effect'),
            ),
            const SizedBox(height: 12),
            const Text(
              'Your clipboard is shared with other apps and may be kept in clipboard history. Paste the key only into your webhook receiver and clear the clipboard afterwards.',
              key: ValueKey('notification-clipboard-privacy'),
            ),
          ],
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(ctx, false),
            child: const Text('Cancel'),
          ),
          FilledButton(
            key: const ValueKey('notification-confirm'),
            onPressed: () => Navigator.pop(ctx, true),
            child: const Text('Continue'),
          ),
        ],
      ),
    );
    if (!mounted ||
        confirmed != true ||
        _busy ||
        _keyBusy ||
        _stale ||
        _pending != null ||
        _data != current ||
        !_offersKeys(channel)) {
      return;
    }
    if (_scroll.hasClients) _scroll.jumpTo(0);
    final epoch = _epoch;
    setState(() {
      _keyBusy = true;
      _problem = null;
      _notice = null;
    });
    String key;
    try {
      key = await widget.api.webhookSigningKey(
        widget.device,
        channel.id,
        channel.revision,
      );
    } catch (e) {
      if (!mounted) return;
      if (epoch != _epoch) {
        if (_keyBusy) setState(() => _keyBusy = false);
        return;
      }
      setState(() {
        _keyBusy = false;
        if (e is LiveError &&
            const {400, 401, 403, 404, 409, 413, 415, 422}.contains(e.status)) {
          _stale = true;
          _problem = e.status == 409
              ? 'The webhook changed or its key is unreadable. Reload and check the server secret before rotating.'
              : e.message;
        } else {
          _problem =
              'Could not retrieve the signing key. Check the connection and try again.';
        }
      });
      return;
    }
    if (!mounted) return;
    if (epoch != _epoch ||
        _data != current ||
        _stale ||
        _busy ||
        _pending != null ||
        !widget.device.browser) {
      if (_keyBusy) setState(() => _keyBusy = false);
      return;
    }
    setState(() => _keyBusy = false);
    final copied = await _showSigningKeyCopy(channel, key);
    if (!mounted) return;
    if (copied) {
      setState(() {
        _problem = null;
        _notice =
            'Signing key for "${channel.name}" copied to clipboard. Clear your clipboard when you are done.';
      });
    }
  }

  Future<bool> _showSigningKeyCopy(_Channel channel, String key) async {
    bool copying = false;
    String? error;
    final copied = await showDialog<bool>(
      context: context,
      barrierDismissible: false,
      builder: (ctx) {
        return StatefulBuilder(
          builder: (ctx, setDialogState) => AlertDialog(
            scrollable: true,
            title: const Text('Signing key ready to copy'),
            content: Column(
              mainAxisSize: MainAxisSize.min,
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text(
                  'The current signing key for "${channel.name}" was retrieved. It is hidden and will only be placed on your clipboard when you choose Copy to clipboard.',
                ),
                const SizedBox(height: 12),
                const Text(
                  'Clipboard privacy: other apps and clipboard history may read the key. Paste it only into your webhook receiver and clear the clipboard afterwards.',
                  key: ValueKey('notification-copy-privacy'),
                ),
                if (error != null) ...[
                  const SizedBox(height: 12),
                  Text(
                    error!,
                    key: const ValueKey('notification-copy-error'),
                    style: TextStyle(color: Theme.of(ctx).colorScheme.error),
                  ),
                ],
              ],
            ),
            actions: [
              TextButton(
                onPressed: copying ? null : () => Navigator.pop(ctx, false),
                child: const Text('Cancel'),
              ),
              FilledButton(
                key: const ValueKey('notification-copy-to-clipboard'),
                onPressed: copying
                    ? null
                    : () async {
                        if (copying || ModalRoute.of(ctx)?.isCurrent != true) {
                          return;
                        }
                        setDialogState(() => copying = true);
                        try {
                          await Clipboard.setData(ClipboardData(text: key));
                        } catch (_) {
                          if (ctx.mounted) {
                            setDialogState(() {
                              copying = false;
                              error =
                                  'Could not confirm the clipboard update. Check clipboard permissions and try again.';
                            });
                          }
                          return;
                        }
                        if (ctx.mounted &&
                            ModalRoute.of(ctx)?.isCurrent == true) {
                          Navigator.pop(ctx, true);
                        }
                      },
                child: const Text('Copy to clipboard'),
              ),
            ],
          ),
        );
      },
    );
    return copied == true;
  }

  Future<void> _askRotate(_Channel channel) async {
    final current = _data;
    if (!_editable || current == null || !_offersKeys(channel)) return;
    final confirmed = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        scrollable: true,
        title: Text('Rotate signing key for "${channel.name}"?'),
        content: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Text(
              'The old signing key for "${channel.name}" becomes invalid immediately.',
              key: const ValueKey('notification-confirm-effect'),
            ),
            const SizedBox(height: 8),
            const Text('Update your webhook receiver with the new key.'),
            const SizedBox(height: 4),
            const Text('Queued messages may use the new key.'),
            const SizedBox(height: 12),
            const Text(
              'This applies to all profiles.',
              key: ValueKey('notification-confirm-scope'),
            ),
          ],
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(ctx, false),
            child: const Text('Cancel'),
          ),
          FilledButton(
            key: const ValueKey('notification-confirm'),
            onPressed: () => Navigator.pop(ctx, true),
            child: const Text('Rotate for all profiles'),
          ),
        ],
      ),
    );
    if (!mounted ||
        confirmed != true ||
        _busy ||
        _keyBusy ||
        _stale ||
        _pending != null ||
        _data != current ||
        !_offersKeys(channel)) {
      return;
    }
    final request = (
      body: <String, dynamic>{
        'id': channel.id,
        'revision': channel.revision,
        'confirm': true,
      },
      key: draftKey(),
      notice:
          'Signing key rotated for "${channel.name}" across all profiles. The old key is invalid now. Use Copy signing key to update your webhook receiver.',
      rotate: true,
    );
    setState(() {
      _pending = request;
      _notice = null;
      _problem = null;
    });
    await _send(request);
  }

  Future<void> _send(_Request request) async {
    if (!widget.device.browser ||
        _busy ||
        _keyBusy ||
        _stale ||
        _pending == null ||
        _pending?.key != request.key) {
      return;
    }
    if (_scroll.hasClients) _scroll.jumpTo(0);
    setState(() {
      _busy = true;
      _problem = null;
      _notice = null;
    });
    try {
      if (request.rotate) {
        await widget.api.rotateWebhookSigningKey(
          widget.device,
          request.body,
          request.key,
        );
      } else {
        await widget.api.saveNotificationPreferences(
          widget.device,
          request.body,
          request.key,
        );
      }
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _busy = false;
        if (e is LiveError &&
            const {400, 401, 403, 404, 409, 413, 415, 422}.contains(e.status)) {
          _pending = null;
          _stale = true;
          _problem = e.status == 409
              ? (request.rotate
                    ? 'This webhook changed elsewhere. Reload to review it.'
                    : 'Notification preferences changed elsewhere. Reload to review them.')
              : e.message;
        } else {
          _problem =
              'Change unconfirmed. Retry the same change or reopen this screen to check.';
        }
      });
      return;
    }
    if (!mounted) return;
    setState(() {
      _busy = false;
      _pending = null;
      _stale = false;
      _data = null;
      _notice = request.notice;
    });
    await _load(keepNotice: true);
  }

  Future<void> _leave() async {
    if (_busy) return;
    if (_pending == null) {
      if (mounted) Navigator.pop(context);
      return;
    }
    final close = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: const Text('Leave without confirming?'),
        content: const Text(
          'Your change may have been saved. Reload before making another edit.',
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(ctx, false),
            child: const Text('Stay'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(ctx, true),
            child: const Text('Leave'),
          ),
        ],
      ),
    );
    if (mounted && close == true) Navigator.pop(context);
  }

  String _typeLabel(String type) =>
      _channelTypeLabels[type.toUpperCase()] ?? type;

  String _failureLabel(int failures) => failures == 1
      ? '1 failed delivery in a row'
      : '$failures failed deliveries in a row';

  Widget _channelCard(
    _Channel channel,
    _NotificationPreferences data,
    bool editable,
  ) {
    final theme = Theme.of(context);
    final failureText = _failureLabel(channel.failures);
    return Card(
      key: ValueKey('notification-channel-${channel.id}'),
      margin: const EdgeInsets.only(bottom: 12),
      child: Padding(
        padding: const EdgeInsets.fromLTRB(12, 12, 12, 4),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Text(channel.name, style: theme.textTheme.titleMedium),
            const SizedBox(height: 2),
            Text(
              '${_typeLabel(channel.type)} · ${channel.paused ? 'Paused' : 'Active'}',
              style: theme.textTheme.bodySmall?.copyWith(
                color: theme.colorScheme.onSurfaceVariant,
              ),
            ),
            if (channel.paused) ...[
              const SizedBox(height: 8),
              Container(
                padding: const EdgeInsets.all(10),
                decoration: BoxDecoration(
                  color: theme.colorScheme.tertiaryContainer,
                  borderRadius: BorderRadius.circular(10),
                ),
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.stretch,
                  children: [
                    Text(
                      'Paused after $failureText.',
                      key: ValueKey('notification-paused-${channel.id}'),
                      style: theme.textTheme.bodySmall?.copyWith(
                        color: theme.colorScheme.onTertiaryContainer,
                      ),
                    ),
                    const SizedBox(height: 8),
                    Align(
                      alignment: Alignment.centerLeft,
                      child: OutlinedButton(
                        key: ValueKey('notification-resume-${channel.id}'),
                        onPressed: editable
                            ? () {
                                _askResume(channel);
                              }
                            : null,
                        child: const Text('Resume channel'),
                      ),
                    ),
                  ],
                ),
              ),
            ] else if (channel.failures > 0) ...[
              const SizedBox(height: 4),
              Text(failureText, style: theme.textTheme.bodySmall),
            ],
            if (_offersKeys(channel)) ...[
              const SizedBox(height: 8),
              Wrap(
                spacing: 8,
                runSpacing: 4,
                children: [
                  OutlinedButton(
                    key: ValueKey('notification-webhook-copy-${channel.id}'),
                    onPressed: editable
                        ? () {
                            _copySigningKey(channel);
                          }
                        : null,
                    child: const Text('Copy signing key'),
                  ),
                  OutlinedButton(
                    key: ValueKey('notification-webhook-rotate-${channel.id}'),
                    onPressed: editable
                        ? () {
                            _askRotate(channel);
                          }
                        : null,
                    child: const Text('Rotate signing key'),
                  ),
                ],
              ),
            ],
            SwitchListTile(
              key: ValueKey('notification-onlyNew-${channel.id}'),
              contentPadding: EdgeInsets.zero,
              title: const Text("Only when there's something new"),
              subtitle: const Text(
                'A run that found nothing new and had no failures sends nothing.',
              ),
              value: channel.onlyNew,
              onChanged: editable
                  ? (_) {
                      _askOnlyNew(channel);
                    }
                  : null,
            ),
            const Divider(height: 12),
            Padding(
              padding: const EdgeInsets.only(top: 4, bottom: 2),
              child: Text('Events', style: theme.textTheme.labelLarge),
            ),
            for (final event in data.events)
              SwitchListTile(
                key: ValueKey('notification-event-${channel.id}-${event.key}'),
                contentPadding: EdgeInsets.zero,
                title: Text(event.label),
                subtitle: event.hint.isEmpty ? null : Text(event.hint),
                value: channel.events[event.key] ?? false,
                onChanged: editable
                    ? (_) {
                        _askEvent(channel, event);
                      }
                    : null,
              ),
            if (data.events.isEmpty)
              const Padding(
                padding: EdgeInsets.symmetric(vertical: 4),
                child: Text('No events are available.'),
              ),
            const SizedBox(height: 4),
          ],
        ),
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    final data = _data;
    final editable = _editable;
    final pending = _pending;
    final canRetry =
        widget.device.browser &&
        data != null &&
        pending != null &&
        !_busy &&
        !_keyBusy;
    final theme = Theme.of(context);
    final errorStyle = TextStyle(color: theme.colorScheme.error);

    return PopScope<void>(
      canPop: !_busy && _pending == null,
      onPopInvokedWithResult: (didPop, _) {
        if (!didPop && !_busy) _leave();
      },
      child: Scaffold(
        appBar: AppBar(
          title: const Text('Notification preferences'),
          actions: [
            IconButton(
              key: const ValueKey('notification-refresh'),
              tooltip: 'Reload notification preferences',
              onPressed: _busy || _pending != null || !widget.device.browser
                  ? null
                  : () {
                      _load();
                    },
              icon: const Icon(Icons.refresh),
            ),
          ],
        ),
        bottomNavigationBar: data == null || pending == null
            ? null
            : SafeArea(
                minimum: const EdgeInsets.all(16),
                child: FilledButton(
                  key: const ValueKey('notification-retry'),
                  onPressed: _busy || !canRetry
                      ? null
                      : () {
                          _send(pending);
                        },
                  child: const Text('Retry same change'),
                ),
              ),
        body: SafeArea(
          child: ListView(
            controller: _scroll,
            padding: const EdgeInsets.fromLTRB(16, 16, 16, 24),
            children: [
              if (_busy || _keyBusy) const LinearProgressIndicator(),
              if (_problem != null) ...[
                Semantics(
                  liveRegion: true,
                  child: Text(_problem!, style: errorStyle),
                ),
                const SizedBox(height: 8),
              ],
              if (_notice != null) ...[
                Semantics(liveRegion: true, child: Text(_notice!)),
                const SizedBox(height: 8),
              ],
              if (!_busy && widget.device.browser && (data == null || _stale))
                OutlinedButton(
                  key: const ValueKey('notification-reload'),
                  onPressed: () => _load(),
                  child: const Text('Reload preferences'),
                ),
              if (data == null && _busy)
                const Padding(
                  padding: EdgeInsets.symmetric(vertical: 24),
                  child: Text('Loading notification preferences…'),
                ),
              if (data != null) ...[
                const Text(
                  'Changes apply to all profiles and are saved one at a time.',
                ),
                const SizedBox(height: 8),
                Container(
                  key: const ValueKey('notification-legacy-note'),
                  padding: const EdgeInsets.all(12),
                  decoration: BoxDecoration(
                    color: theme.colorScheme.surfaceContainerHighest,
                    borderRadius: BorderRadius.circular(12),
                  ),
                  child: Row(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Icon(
                        Icons.info_outline,
                        size: 20,
                        color: theme.colorScheme.onSurfaceVariant,
                      ),
                      const SizedBox(width: 8),
                      Expanded(
                        child: Text(
                          'Resuming delivery can send queued messages. Verify destinations in legacy settings before enabling alerts or resuming delivery.',
                          style: theme.textTheme.bodySmall,
                        ),
                      ),
                    ],
                  ),
                ),
                const SizedBox(height: 16),
                if (data.channels.isEmpty)
                  const Padding(
                    padding: EdgeInsets.symmetric(vertical: 12),
                    child: Text('No notification channels are set up yet.'),
                  ),
                for (final channel in data.channels)
                  Builder(
                    builder: (_) => _channelCard(channel, data, editable),
                  ),
                const SizedBox(height: 8),
              ],
            ],
          ),
        ),
      ),
    );
  }
}
