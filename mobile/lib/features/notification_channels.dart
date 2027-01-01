import 'package:flutter/material.dart';

import '../data/live_api.dart';

const _ntfyPublicWarning =
    'Anyone who knows this topic can read these messages. Use a hard-to-guess topic or an access token.';
const _definitiveStatuses = {400, 401, 403, 404, 409, 413, 415, 422};
final _revisionPattern = RegExp(r'^[a-f0-9]{64}$');
final _emailPattern = RegExp(
  r'^[a-zA-Z0-9.!#$%&*+/=?^_{|}~\x27-]{1,64}@([a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?\.)+[a-zA-Z]{2,63}$',
);
bool _validAddress(String value) =>
    value.length <= 254 &&
    !value.startsWith('.') &&
    !value.contains('..') &&
    !value.contains('.@') &&
    _emailPattern.hasMatch(value);
final _hostLabel = RegExp(r'^[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?$');

bool _validHost(String value) {
  if (value.isEmpty || value.length > 253) return false;
  if (!value.contains(':')) return value.split('.').every(_hostLabel.hasMatch);
  try {
    Uri.parseIPv6Address(value);
    return !value.contains('%');
  } on FormatException {
    return false;
  }
}

final _topicPattern = RegExp(r'^[-_A-Za-z0-9]{1,64}$');

bool _hasControl(String text) =>
    text.runes.any((rune) => rune < 0x20 || (rune >= 0x7f && rune <= 0x9f));

bool _validId(String value) =>
    value.isNotEmpty &&
    value.length <= 100 &&
    value == value.trim() &&
    !_hasControl(value);

bool _validName(String value) =>
    value.trim().isNotEmpty && value.length <= 60 && !_hasControl(value);

bool _validHttps(String value) {
  if (value.isEmpty || value.length > 2000 || _hasControl(value)) return false;
  if (value.contains(RegExp(r'[\s\\#]'))) return false;
  final uri = Uri.tryParse(value);
  return uri != null &&
      uri.scheme.toLowerCase() == 'https' &&
      uri.userInfo.isEmpty &&
      !uri.authority.contains('@') &&
      uri.port > 0 &&
      uri.port <= 65535 &&
      _validHost(uri.host);
}

enum _ChannelType {
  email('EMAIL', 'Email'),
  webhook('WEBHOOK', 'Webhook'),
  ntfy('NTFY', 'ntfy');

  const _ChannelType(this.wire, this.label);
  final String wire, label;

  static _ChannelType? fromWire(String value) {
    for (final type in values) {
      if (type.wire == value) return type;
    }
    return null;
  }
}

class _Channel {
  const _Channel({
    required this.id,
    required this.name,
    required this.type,
    required this.revision,
    required this.hasSecret,
    required this.deliveries,
    required this.active,
  });

  final String id, name, revision;
  final _ChannelType type;
  final bool hasSecret;
  final int deliveries, active;
}

class _ChannelsData {
  const _ChannelsData(this.revision, this.channels);
  final String revision;
  final List<_Channel> channels;

  static _ChannelsData parse(Json raw) {
    if (raw.length != 2 ||
        !raw.containsKey('revision') ||
        !raw.containsKey('channels')) {
      throw const FormatException('Invalid notification channels.');
    }
    final revision = raw['revision'];
    final rows = raw['channels'];
    if (revision is! String ||
        !_revisionPattern.hasMatch(revision) ||
        rows is! List ||
        rows.length > 500) {
      throw const FormatException('Invalid notification channels.');
    }
    final ids = <String>{};
    final channels = <_Channel>[];
    for (final row in rows) {
      if (row is! Json || row.length != 7 || !row.containsKey('id')) {
        throw const FormatException('Invalid notification channels.');
      }
      final id = row['id'];
      final name = row['name'];
      final type = row['type'];
      final channelRevision = row['revision'];
      final hasSecret = row['hasSecret'];
      final deliveries = row['deliveries'];
      final active = row['active'];
      final parsedType = type is String ? _ChannelType.fromWire(type) : null;
      if (id is! String ||
          !_validId(id) ||
          !ids.add(id) ||
          name is! String ||
          !_validName(name) ||
          parsedType == null ||
          channelRevision is! String ||
          !_revisionPattern.hasMatch(channelRevision) ||
          hasSecret is! bool ||
          deliveries is! int ||
          deliveries < 0 ||
          active is! int ||
          active < 0 ||
          active > deliveries) {
        throw const FormatException('Invalid notification channels.');
      }
      channels.add(
        _Channel(
          id: id,
          name: name,
          type: parsedType,
          revision: channelRevision,
          hasSecret: hasSecret,
          deliveries: deliveries,
          active: active,
        ),
      );
    }
    return _ChannelsData(revision, List.unmodifiable(channels));
  }
}

class _Draft {
  const _Draft({
    required this.title,
    required this.confirmLabel,
    required this.effects,
    required this.body,
    required this.notice,
    this.hostLine,
    this.ntfyWarning,
    this.noDestinations = false,
  });

  final String title, confirmLabel, notice;
  final List<String> effects;
  final Json body;
  final String? hostLine, ntfyWarning;
  final bool noDestinations;
}

const _testConflictMessage =
    'The channel is busy, has changed, or cannot send to this destination. Reload and check the receiver before starting a new test.';
const _testRetryNote =
    'Retry uses the original request key to avoid sending a duplicate.';
const _testUnconfirmedMessage =
    'Delivery unconfirmed. Retry this request here or check the receiver before starting a new test.';
String _testUnknown(String name) =>
    'Delivery unconfirmed for "$name". Vitae won’t resend automatically. Check the receiver before starting a new test.';
String _testFailed(String name) =>
    'The test sample to "$name" failed. Check the saved destination and delivery log.';

typedef _Pending = ({
  Json body,
  String key,
  String notice,
  bool test,
  String name,
});

class NotificationChannelsScreen extends StatefulWidget {
  const NotificationChannelsScreen({
    super.key,
    required this.api,
    required this.device,
    this.testSends = false,
  });

  final LiveApi api;
  final Device device;
  final bool testSends;

  @override
  State<NotificationChannelsScreen> createState() =>
      _NotificationChannelsScreenState();
}

class _NotificationChannelsScreenState
    extends State<NotificationChannelsScreen> {
  _ChannelsData? _data;
  _Pending? _pending;
  String? _problem, _notice;
  bool _busy = false, _stale = false, _formOpen = false, _confirming = false;
  _Channel? _editing;
  int _formNonce = 0;
  final _scroll = ScrollController();

  @override
  void initState() {
    super.initState();
    if (widget.device.browser) {
      _load();
    } else {
      _problem =
          'Notification channels are available only in the signed-in web app.';
    }
  }

  @override
  void dispose() {
    _scroll.dispose();
    super.dispose();
  }

  bool get _editable =>
      widget.device.browser &&
      _data != null &&
      !_busy &&
      !_stale &&
      _pending == null;

  Future<void> _load({
    bool keepNotice = false,
    bool keepProblem = false,
  }) async {
    if (_busy || _pending != null || !widget.device.browser) return;
    if (_scroll.hasClients) _scroll.jumpTo(0);
    setState(() {
      _busy = true;
      if (!keepProblem) _problem = null;
      if (!keepNotice) _notice = null;
      _formOpen = false;
      _editing = null;
    });
    try {
      final fresh = _ChannelsData.parse(
        await widget.api.notificationChannels(widget.device),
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
        final message = e is LiveError
            ? e.message
            : 'Could not load notification channels. Check the connection and try again.';
        _problem = keepProblem && _problem != null
            ? '$_problem\n$message'
            : message;
      });
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  void _openForm([_Channel? channel]) {
    if (!_editable || _formOpen) return;
    setState(() {
      _formOpen = true;
      _editing = channel;
      _formNonce += 1;
      _problem = null;
      _notice = null;
    });
    if (_scroll.hasClients) _scroll.jumpTo(0);
  }

  void _cancelForm() {
    if (_busy) return;
    setState(() {
      _formOpen = false;
      _editing = null;
    });
  }

  Future<void> _confirm(_Draft draft) async {
    final current = _data;
    if (_confirming || !_editable || current == null) return;
    _confirming = true;
    final theme = Theme.of(context);
    final confirmed = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        scrollable: true,
        title: Text(draft.title),
        content: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            for (var i = 0; i < draft.effects.length; i++) ...[
              if (i > 0) const SizedBox(height: 6),
              Text(
                draft.effects[i],
                key: ValueKey('channel-confirm-effect-$i'),
              ),
            ],
            if (draft.hostLine != null) ...[
              const SizedBox(height: 8),
              Text(
                draft.hostLine!,
                key: const ValueKey('channel-confirm-host'),
              ),
            ],
            if (draft.ntfyWarning != null) ...[
              const SizedBox(height: 12),
              Text(
                draft.ntfyWarning!,
                key: const ValueKey('channel-confirm-ntfy-warning'),
                style: TextStyle(color: theme.colorScheme.error),
              ),
            ],
            if (draft.noDestinations) ...[
              const SizedBox(height: 12),
              const Text(
                'Saved destination settings are not returned. Only the complete destination you enter is replaced.',
                key: ValueKey('channel-confirm-no-destinations'),
              ),
            ],
            const SizedBox(height: 12),
            const Text(
              'Legacy delivery is still required. Verify the destination in legacy settings before relying on alerts.',
              key: ValueKey('channel-confirm-legacy'),
            ),
            const SizedBox(height: 8),
            const Text(
              'Applies to all profiles.',
              key: ValueKey('channel-confirm-scope'),
            ),
          ],
        ),
        actions: [
          TextButton(
            key: const ValueKey('channel-confirm-cancel'),
            onPressed: () => Navigator.pop(ctx, false),
            child: const Text('Cancel'),
          ),
          FilledButton(
            key: const ValueKey('channel-confirm'),
            onPressed: () => Navigator.pop(ctx, true),
            child: Text(draft.confirmLabel),
          ),
        ],
      ),
    );
    _confirming = false;
    if (!mounted || confirmed != true || !_editable || _data != current) {
      return;
    }
    final _Pending pending = (
      body: draft.body,
      key: draftKey(),
      notice: draft.notice,
      test: false,
      name: '',
    );
    setState(() {
      _formOpen = false;
      _editing = null;
      _pending = pending;
      _problem = null;
      _notice = null;
    });
    await _send(pending);
  }

  Future<void> _askDelete(_Channel channel) async {
    if (!_editable || _formOpen || channel.active > 0) return;
    final records = channel.deliveries == 1
        ? '1 delivery record'
        : '${channel.deliveries} delivery records';
    await _confirm(
      _Draft(
        title: 'Delete "${channel.name}" for all profiles?',
        confirmLabel: 'Delete for all profiles',
        effects: ['Deletes the channel and $records for all profiles.'],
        body: <String, dynamic>{
          'action': 'delete',
          'id': channel.id,
          'revision': channel.revision,
          'confirm': true,
        },
        notice: 'Channel "${channel.name}" deleted for all profiles.',
      ),
    );
  }

  Future<void> _askTest(_Channel channel) async {
    final current = _data;
    if (!widget.testSends ||
        _confirming ||
        !_editable ||
        _formOpen ||
        current == null) {
      return;
    }
    _confirming = true;
    final theme = Theme.of(context);
    final effects = <String>[
      'This sends one real notification now.',
      'The sample includes the channel name "${channel.name}", even while the channel is paused.',
      'Check the saved destination before sending. Saved destination settings are not returned.',
    ];
    final confirmed = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        scrollable: true,
        title: Text('Send a test to "${channel.name}"?'),
        content: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            for (var i = 0; i < effects.length; i++) ...[
              if (i > 0) const SizedBox(height: 6),
              Text(effects[i], key: ValueKey('channel-test-effect-$i')),
            ],
            if (channel.type == _ChannelType.ntfy) ...[
              const SizedBox(height: 12),
              Text(
                _ntfyPublicWarning,
                key: const ValueKey('channel-test-ntfy-warning'),
                style: TextStyle(color: theme.colorScheme.error),
              ),
            ],
          ],
        ),
        actions: [
          TextButton(
            key: const ValueKey('channel-test-cancel'),
            onPressed: () => Navigator.pop(ctx, false),
            child: const Text('Cancel'),
          ),
          FilledButton(
            key: const ValueKey('channel-test-confirm'),
            onPressed: () => Navigator.pop(ctx, true),
            child: const Text('Send once'),
          ),
        ],
      ),
    );
    _confirming = false;
    if (!mounted ||
        confirmed != true ||
        !_editable ||
        _formOpen ||
        _data != current) {
      return;
    }
    final _Pending pending = (
      body: <String, dynamic>{
        'id': channel.id,
        'revision': channel.revision,
        'confirm': true,
      },
      key: draftKey(),
      notice: 'Test sample sent to "${channel.name}".',
      test: true,
      name: channel.name,
    );
    setState(() {
      _pending = pending;
      _problem = null;
      _notice = null;
    });
    await _send(pending);
  }

  Future<void> _send(_Pending request) async {
    if (!widget.device.browser ||
        _busy ||
        _stale ||
        _pending?.key != request.key) {
      return;
    }
    if (_scroll.hasClients) _scroll.jumpTo(0);
    setState(() {
      _busy = true;
      _problem = null;
      _notice = null;
    });
    String? outcome;
    try {
      if (request.test) {
        outcome = await widget.api.testNotificationChannel(
          widget.device,
          request.body,
          request.key,
        );
      } else {
        await widget.api.saveNotificationChannel(
          widget.device,
          request.body,
          request.key,
        );
      }
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _busy = false;
        if (e is LiveError && _definitiveStatuses.contains(e.status)) {
          _pending = null;
          _stale = true;
          _problem = e.status == 409
              ? (request.test
                    ? _testConflictMessage
                    : 'Notification channels changed elsewhere. Reload before trying again.')
              : e.message;
        } else {
          _problem = request.test
              ? _testUnconfirmedMessage
              : 'Change unconfirmed. Retry the same change or reopen this screen to check.';
        }
      });
      return;
    }
    if (!mounted) return;
    if (!request.test) {
      setState(() {
        _busy = false;
        _pending = null;
        _stale = false;
        _data = null;
        _notice = request.notice;
      });
      await _load(keepNotice: true);
      return;
    }
    String? notice;
    String? problem;
    if (outcome == 'SENT') {
      notice = request.notice;
    } else if (outcome == 'FAILED') {
      problem = _testFailed(request.name);
    } else {
      // UNKNOWN, or anything unrecognised, is never resent automatically.
      problem = _testUnknown(request.name);
    }
    setState(() {
      _busy = false;
      _pending = null;
      _stale = false;
      _data = null;
      _notice = notice;
      _problem = problem;
    });
    await _load(keepNotice: true, keepProblem: problem != null);
  }

  static String _secretTitle(_ChannelType type) =>
      type == _ChannelType.email ? 'SMTP password' : 'access token';

  String _credentialHostLine(_ChannelType type, String host) =>
      'New ${_secretTitle(type)} for $host.';

  String? _ntfyWarning({
    required _ChannelType type,
    required bool hasToken,
    required bool hostKnown,
    String? host,
  }) {
    if (type != _ChannelType.ntfy || hasToken) return null;
    // Saved destinations are not returned, so warn unless a known host is private.
    if (!hostKnown) return _ntfyPublicWarning;
    final normalized = (host ?? '').toLowerCase();
    return normalized == 'ntfy.sh' || normalized.endsWith('.ntfy.sh')
        ? _ntfyPublicWarning
        : null;
  }

  _Draft _createDraft(_FormResult result, String listRevision) {
    final rawSecret = result.secret;
    final setSecret = rawSecret.trim().isNotEmpty;
    final Json secret;
    if (result.type == _ChannelType.webhook) {
      secret = <String, dynamic>{'action': 'keep'};
    } else if (setSecret) {
      secret = <String, dynamic>{'action': 'set', 'value': rawSecret};
    } else {
      secret = <String, dynamic>{'action': 'clear'};
    }
    final host = result.host!;
    final warning = _ntfyWarning(
      type: result.type,
      hasToken: setSecret,
      hostKnown: true,
      host: host,
    );
    return _Draft(
      title: 'Add "${result.name}" for all profiles?',
      confirmLabel: 'Add for all profiles',
      effects: ['Creates a new ${result.type.label} channel for all profiles.'],
      body: <String, dynamic>{
        'action': 'create',
        'revision': listRevision,
        'confirm': true,
        'type': result.type.wire,
        'name': result.name,
        'config': result.config,
        'secret': secret,
      },
      notice: 'Channel "${result.name}" added for all profiles.',
      hostLine: setSecret
          ? _credentialHostLine(result.type, host)
          : 'Destination host: $host.',
      ntfyWarning: warning,
    );
  }

  _Draft _updateDraft(_Channel channel, _FormResult result) {
    final replace = result.replace && channel.active == 0;
    final host = replace ? result.host! : null;
    final Json secret;
    if (channel.type == _ChannelType.webhook) {
      secret = <String, dynamic>{'action': 'keep'};
    } else if (!replace) {
      secret = <String, dynamic>{
        'action': result.clearSecret ? 'clear' : 'keep',
      };
    } else {
      secret = result.secret.trim().isNotEmpty
          ? <String, dynamic>{'action': 'set', 'value': result.secret}
          : <String, dynamic>{'action': 'clear'};
    }
    final setSecret = secret['action'] == 'set';
    final cleared = secret['action'] == 'clear';
    final warning = _ntfyWarning(
      type: channel.type,
      hasToken: setSecret || (!replace && channel.hasSecret && !cleared),
      hostKnown: replace,
      host: host,
    );
    final effects = <String>[];
    final renamed = result.name != channel.name;
    if (replace) {
      effects.add('Replaces the saved destination for all profiles.');
      if (renamed) effects.add('Renames the channel for all profiles.');
    } else if (renamed) {
      effects.add('Renames the channel for all profiles.');
    } else if (!result.clearSecret) {
      effects.add('Keeps the channel name unchanged for all profiles.');
    }
    if (setSecret) {
      effects.add(
        channel.hasSecret
            ? 'Replaces the saved ${_secretTitle(channel.type)}.'
            : 'Saves a new ${_secretTitle(channel.type)}.',
      );
    } else if (cleared && channel.hasSecret) {
      effects.add(
        replace
            ? 'Removes the saved ${_secretTitle(channel.type)} because the destination changes.'
            : 'Removes the saved ${_secretTitle(channel.type)}.',
      );
    }
    String? hostLine;
    if (replace) {
      hostLine = setSecret
          ? _credentialHostLine(channel.type, host!)
          : 'New destination host: $host.';
    }
    return _Draft(
      title: 'Save changes to "${result.name}" for all profiles?',
      confirmLabel: 'Save for all profiles',
      effects: effects,
      body: <String, dynamic>{
        'action': 'update',
        'id': channel.id,
        'revision': channel.revision,
        'confirm': true,
        'name': result.name,
        'secret': secret,
        if (replace) 'config': result.config,
      },
      notice: 'Channel "${result.name}" updated for all profiles.',
      hostLine: hostLine,
      ntfyWarning: warning,
      noDestinations: true,
    );
  }

  Future<void> _submitDraft(_FormResult result) async {
    final current = _data;
    if (!_editable || !_formOpen || current == null) return;
    final existing = _editing;
    final draft = existing == null
        ? _createDraft(result, current.revision)
        : _updateDraft(existing, result);
    await _confirm(draft);
  }

  Widget _note(String text, Key key) {
    final theme = Theme.of(context);
    return Container(
      key: key,
      margin: const EdgeInsets.only(bottom: 8),
      padding: const EdgeInsets.all(10),
      decoration: BoxDecoration(
        color: theme.colorScheme.surfaceContainerHighest,
        borderRadius: BorderRadius.circular(10),
      ),
      child: Text(text, style: theme.textTheme.bodySmall),
    );
  }

  static String _deliveriesLabel(int count) =>
      '$count ${count == 1 ? 'delivery' : 'deliveries'}';

  static String _activeLabel(int count) => count == 0
      ? 'No active deliveries'
      : '$count active ${count == 1 ? 'delivery' : 'deliveries'}';

  Widget _channelCard(_Channel channel, bool actionsEnabled) {
    final theme = Theme.of(context);
    final active = channel.active;
    final blocked = active > 0;
    final blockedMessage = active == 1
        ? '1 active delivery blocks deletion and changing the destination or secret. Renaming is allowed.'
        : '$active active deliveries block deletion and changing the destination or secret. Renaming is allowed.';
    return Card(
      key: ValueKey('channel-${channel.id}'),
      margin: const EdgeInsets.only(bottom: 10),
      child: Padding(
        padding: const EdgeInsets.fromLTRB(12, 12, 12, 8),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Text(channel.name, style: theme.textTheme.titleMedium),
            const SizedBox(height: 2),
            Text(
              '${channel.type.label} · ${_deliveriesLabel(channel.deliveries)} · ${_activeLabel(active)}',
              style: theme.textTheme.bodySmall?.copyWith(
                color: theme.colorScheme.onSurfaceVariant,
              ),
            ),
            if (blocked) ...[
              const SizedBox(height: 8),
              Text(
                blockedMessage,
                key: ValueKey('channel-active-${channel.id}'),
                style: theme.textTheme.bodySmall,
              ),
            ],
            const SizedBox(height: 6),
            Wrap(
              spacing: 8,
              runSpacing: 4,
              children: [
                if (widget.testSends)
                  OutlinedButton(
                    key: ValueKey('channel-test-${channel.id}'),
                    onPressed: actionsEnabled
                        ? () {
                            _askTest(channel);
                          }
                        : null,
                    child: const Text('Send a test'),
                  ),
                OutlinedButton(
                  key: ValueKey('channel-edit-${channel.id}'),
                  onPressed: actionsEnabled ? () => _openForm(channel) : null,
                  child: const Text('Edit'),
                ),
                OutlinedButton(
                  key: ValueKey('channel-delete-${channel.id}'),
                  onPressed: actionsEnabled && !blocked
                      ? () {
                          _askDelete(channel);
                        }
                      : null,
                  child: const Text('Delete'),
                ),
              ],
            ),
          ],
        ),
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    final data = _data;
    final pending = _pending;
    final theme = Theme.of(context);
    final errorStyle = TextStyle(color: theme.colorScheme.error);
    final actionsEnabled = _editable && !_formOpen;
    final canReload =
        widget.device.browser && !_busy && _pending == null && !_formOpen;

    return Scaffold(
      appBar: AppBar(
        title: const Text('Notification channels'),
        actions: [
          IconButton(
            key: const ValueKey('channel-refresh'),
            tooltip: 'Reload notification channels',
            onPressed: canReload ? _load : null,
            icon: const Icon(Icons.refresh),
          ),
        ],
      ),
      bottomNavigationBar: data == null || pending == null
          ? null
          : SafeArea(
              minimum: const EdgeInsets.all(16),
              child: Column(
                mainAxisSize: MainAxisSize.min,
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  if (pending.test) ...[
                    Text(
                      _testRetryNote,
                      key: const ValueKey('channel-retry-note'),
                      style: theme.textTheme.bodySmall,
                    ),
                    const SizedBox(height: 8),
                  ],
                  FilledButton(
                    key: const ValueKey('channel-retry'),
                    onPressed: _busy || _stale ? null : () => _send(pending),
                    child: Text(
                      pending.test ? 'Retry same test' : 'Retry same change',
                    ),
                  ),
                ],
              ),
            ),
      body: SafeArea(
        child: ListView(
          controller: _scroll,
          padding: const EdgeInsets.fromLTRB(16, 16, 16, 24),
          children: [
            if (_busy) const LinearProgressIndicator(),
            if (_problem != null) ...[
              const SizedBox(height: 4),
              Semantics(
                liveRegion: true,
                child: Text(
                  _problem!,
                  key: const ValueKey('channel-problem'),
                  style: errorStyle,
                ),
              ),
              const SizedBox(height: 8),
            ],
            if (_notice != null) ...[
              Semantics(
                liveRegion: true,
                child: Text(_notice!, key: const ValueKey('channel-notice')),
              ),
              const SizedBox(height: 8),
            ],
            if (!_busy && widget.device.browser && (data == null || _stale))
              Padding(
                padding: const EdgeInsets.only(bottom: 8),
                child: Align(
                  alignment: Alignment.centerLeft,
                  child: OutlinedButton(
                    key: const ValueKey('channel-reload'),
                    onPressed: _load,
                    child: const Text('Reload channels'),
                  ),
                ),
              ),
            if (data == null && _busy)
              const Padding(
                padding: EdgeInsets.symmetric(vertical: 24),
                child: Text('Loading notification channels…'),
              ),
            if (data != null) ...[
              const Text(
                'Changes apply to all profiles and are saved one at a time.',
                key: ValueKey('channel-scope-note'),
              ),
              const SizedBox(height: 8),
              _note(
                'Legacy delivery is still required. Verify destinations in legacy settings before relying on alerts.',
                const ValueKey('channel-legacy-note'),
              ),
              _note(
                'Saved destination settings are not returned. Replacements need complete destination details.',
                const ValueKey('channel-no-destinations-note'),
              ),
              if (!_formOpen) ...[
                Align(
                  alignment: Alignment.centerLeft,
                  child: FilledButton(
                    key: const ValueKey('channel-add'),
                    onPressed: _editable ? () => _openForm() : null,
                    child: const Text('Add channel'),
                  ),
                ),
                const SizedBox(height: 10),
              ],
              if (_formOpen)
                _ChannelForm(
                  key: ValueKey(
                    'channel-form-${_editing?.id ?? 'new'}-$_formNonce',
                  ),
                  existing: _editing,
                  onSubmit: _submitDraft,
                  onCancel: _cancelForm,
                ),
              if (data.channels.isEmpty && !_formOpen)
                const Padding(
                  padding: EdgeInsets.symmetric(vertical: 8),
                  child: Text('No notification channels are set up yet.'),
                ),
              for (final channel in data.channels)
                if (!(_formOpen && _editing?.id == channel.id))
                  _channelCard(channel, actionsEnabled),
            ],
          ],
        ),
      ),
    );
  }
}

typedef _FormResult = ({
  String name,
  _ChannelType type,
  bool replace,
  bool clearSecret,
  String secret,
  Json? config,
  String? host,
});

class _ChannelForm extends StatefulWidget {
  const _ChannelForm({
    super.key,
    required this.existing,
    required this.onSubmit,
    required this.onCancel,
  });

  final _Channel? existing;
  final Future<void> Function(_FormResult result) onSubmit;
  final VoidCallback onCancel;

  @override
  State<_ChannelForm> createState() => _ChannelFormState();
}

class _ChannelFormState extends State<_ChannelForm> {
  late final TextEditingController _name, _host, _port, _user, _from, _to;
  late final TextEditingController _url, _server, _topic, _secret;
  late _ChannelType _type;
  bool _replace = false, _clearSecret = false;
  String? _error;

  @override
  void initState() {
    super.initState();
    final existing = widget.existing;
    _type = existing?.type ?? _ChannelType.email;
    _name = TextEditingController(text: existing?.name ?? '');
    _host = TextEditingController();
    _port = TextEditingController(text: existing == null ? '587' : '');
    _user = TextEditingController();
    _from = TextEditingController();
    _to = TextEditingController();
    _url = TextEditingController();
    _server = TextEditingController(
      text: existing == null ? 'https://ntfy.sh' : '',
    );
    _topic = TextEditingController();
    _secret = TextEditingController();
  }

  @override
  void dispose() {
    _secret.clear();
    for (final controller in [
      _name,
      _host,
      _port,
      _user,
      _from,
      _to,
      _url,
      _server,
      _topic,
      _secret,
    ]) {
      controller.dispose();
    }
    super.dispose();
  }

  void _selectType(_ChannelType type) {
    if (widget.existing != null || type == _type) return;
    setState(() {
      _type = type;
      _secret.clear();
      _error = null;
    });
  }

  void _fail(String message) => setState(() => _error = message);

  static ({Json? config, String? host, String? error}) _invalid(String error) =>
      (config: null, host: null, error: error);

  ({Json? config, String? host, String? error}) _buildConfig() {
    switch (_type) {
      case _ChannelType.email:
        final host = _host.text.trim();
        final portText = _port.text.trim();
        final user = _user.text.trim();
        final from = _from.text.trim();
        final to = _to.text.trim();
        final port = RegExp(r'^\d{1,5}$').hasMatch(portText)
            ? int.tryParse(portText)
            : null;
        if (!_validHost(host)) {
          return _invalid('Enter the SMTP server (up to 253 characters).');
        }
        if (port == null || port < 1 || port > 65535) {
          return _invalid('Enter a port from 1 to 65535.');
        }
        if (user.length > 320 || _hasControl(user)) {
          return _invalid('Enter a user up to 320 characters.');
        }
        if (!_validAddress(from)) {
          return _invalid('Enter a valid From email address.');
        }
        if (!_validAddress(to)) {
          return _invalid('Enter a valid To email address.');
        }
        return (
          config: <String, dynamic>{
            'host': host,
            'port': port,
            'user': user,
            'from': from,
            'to': to,
          },
          host: host,
          error: null,
        );
      case _ChannelType.webhook:
        final url = _url.text.trim();
        if (!_validHttps(url)) {
          return _invalid('Enter an HTTPS webhook address.');
        }
        return (
          config: <String, dynamic>{'url': url},
          host: Uri.parse(url).host,
          error: null,
        );
      case _ChannelType.ntfy:
        final server = _server.text.trim();
        final topic = _topic.text.trim();
        if (!_validHttps(server)) {
          return _invalid('Enter an HTTPS ntfy server address.');
        }
        if (!_topicPattern.hasMatch(topic)) {
          return _invalid('Enter a topic of 1–64 letters, digits, - or _.');
        }
        return (
          config: <String, dynamic>{'server': server, 'topic': topic},
          host: Uri.parse(server).host,
          error: null,
        );
    }
  }

  Future<void> _submit() async {
    final existing = widget.existing;
    final name = _name.text.trim();
    if (_secret.text.trim().length > 1000 || _hasControl(_secret.text)) {
      _fail('Enter up to 1,000 characters without control characters.');
      return;
    }
    if (!_validName(name)) {
      _fail('Enter a name up to 60 characters.');
      return;
    }
    if (existing == null) {
      final built = _buildConfig();
      if (built.error != null) {
        _fail(built.error!);
        return;
      }
      if (_error != null) setState(() => _error = null);
      await widget.onSubmit((
        name: name,
        type: _type,
        replace: false,
        clearSecret: false,
        secret: _type == _ChannelType.webhook ? '' : _secret.text,
        config: built.config,
        host: built.host,
      ));
      return;
    }
    final activeBlocked = existing.active > 0;
    if (activeBlocked && (_replace || _clearSecret)) {
      _fail(
        'Active deliveries block destination and secret changes. Rename instead.',
      );
      return;
    }
    Json? config;
    String? host;
    if (_replace) {
      final built = _buildConfig();
      if (built.error != null) {
        _fail(built.error!);
        return;
      }
      config = built.config;
      host = built.host;
    }
    if (_error != null) setState(() => _error = null);
    await widget.onSubmit((
      name: name,
      type: _type,
      replace: _replace,
      clearSecret: _clearSecret,
      secret: _type == _ChannelType.webhook || !_replace ? '' : _secret.text,
      config: config,
      host: host,
    ));
  }

  Widget _field({
    required Key key,
    required TextEditingController controller,
    required String label,
    String? hint,
    TextInputType? keyboardType,
    bool secret = false,
    int? maxLength,
  }) => Padding(
    padding: const EdgeInsets.only(bottom: 10),
    child: TextField(
      key: key,
      controller: controller,
      keyboardType: keyboardType,
      obscureText: secret,
      autocorrect: false,
      enableSuggestions: false,
      maxLength: maxLength,
      decoration: InputDecoration(
        labelText: label,
        hintText: hint,
        counterText: '',
      ),
    ),
  );

  List<Widget> _configFields() {
    switch (_type) {
      case _ChannelType.email:
        return [
          _field(
            key: const ValueKey('channel-host'),
            controller: _host,
            label: 'SMTP server',
            hint: 'smtp.example.com',
          ),
          _field(
            key: const ValueKey('channel-port'),
            controller: _port,
            label: 'Port',
            hint: '587',
            keyboardType: TextInputType.number,
          ),
          _field(
            key: const ValueKey('channel-user'),
            controller: _user,
            label: 'User',
          ),
          _field(
            key: const ValueKey('channel-from'),
            controller: _from,
            label: 'From',
            keyboardType: TextInputType.emailAddress,
          ),
          _field(
            key: const ValueKey('channel-to'),
            controller: _to,
            label: 'To',
            keyboardType: TextInputType.emailAddress,
          ),
        ];
      case _ChannelType.webhook:
        return [
          _field(
            key: const ValueKey('channel-url'),
            controller: _url,
            label: 'Address',
            hint: 'https://…',
            keyboardType: TextInputType.url,
          ),
          Padding(
            padding: const EdgeInsets.only(bottom: 10),
            child: Text(
              'HTTPS only. Only the host is shown in confirmations; path and query tokens stay hidden.',
              style: Theme.of(context).textTheme.bodySmall,
            ),
          ),
        ];
      case _ChannelType.ntfy:
        return [
          _field(
            key: const ValueKey('channel-server'),
            controller: _server,
            label: 'Server',
            hint: 'https://ntfy.sh',
            keyboardType: TextInputType.url,
          ),
          _field(
            key: const ValueKey('channel-topic'),
            controller: _topic,
            label: 'Topic',
          ),
          Padding(
            padding: const EdgeInsets.only(bottom: 10),
            child: Text(
              'HTTPS only. Topics use up to 64 letters, digits, - or _.',
              style: Theme.of(context).textTheme.bodySmall,
            ),
          ),
        ];
    }
  }

  @override
  Widget build(BuildContext context) {
    final existing = widget.existing;
    final theme = Theme.of(context);
    final activeBlocked = existing != null && existing.active > 0;
    final secretTitle = _type == _ChannelType.email
        ? 'SMTP password'
        : 'access token';
    return Card(
      key: const ValueKey('channel-form'),
      margin: const EdgeInsets.only(top: 2, bottom: 12),
      child: Padding(
        padding: const EdgeInsets.all(12),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Text(
              existing == null ? 'New channel' : 'Edit "${existing.name}"',
              key: const ValueKey('channel-form-title'),
              style: theme.textTheme.titleMedium,
            ),
            const SizedBox(height: 8),
            if (existing == null) ...[
              Wrap(
                spacing: 8,
                runSpacing: 4,
                children: [
                  for (final type in _ChannelType.values)
                    ChoiceChip(
                      key: ValueKey('channel-type-${type.wire}'),
                      label: Text(type.label),
                      selected: _type == type,
                      onSelected: (_) => _selectType(type),
                    ),
                ],
              ),
              const SizedBox(height: 8),
            ] else ...[
              Text('${_type.label} channel', style: theme.textTheme.bodySmall),
              const SizedBox(height: 4),
            ],
            _field(
              key: const ValueKey('channel-name'),
              controller: _name,
              label: 'Name',
              maxLength: 60,
            ),
            if (existing != null)
              SwitchListTile(
                key: const ValueKey('channel-replace'),
                contentPadding: EdgeInsets.zero,
                title: const Text('Replace destination'),
                subtitle: Text(
                  activeBlocked
                      ? 'Active deliveries block changing the destination or secret. You can still rename.'
                      : 'Off keeps the saved destination. On requires all destination details again.',
                ),
                value: _replace,
                onChanged: activeBlocked
                    ? null
                    : (value) {
                        setState(() {
                          _replace = value;
                          _clearSecret = false;
                          _secret.clear();
                          _error = null;
                        });
                      },
              ),
            if (existing != null &&
                !_replace &&
                _type != _ChannelType.webhook) ...[
              if (existing.hasSecret)
                CheckboxListTile(
                  key: const ValueKey('channel-clear-secret'),
                  contentPadding: EdgeInsets.zero,
                  controlAffinity: ListTileControlAffinity.leading,
                  title: Text('Remove saved $secretTitle'),
                  subtitle: const Text(
                    'Leaves the saved destination unchanged.',
                  ),
                  value: _clearSecret,
                  onChanged: activeBlocked
                      ? null
                      : (value) {
                          setState(() {
                            _clearSecret = value ?? false;
                            _error = null;
                          });
                        },
                )
              else
                Padding(
                  padding: const EdgeInsets.only(bottom: 6),
                  child: Text(
                    'No $secretTitle is saved.',
                    style: theme.textTheme.bodySmall,
                  ),
                ),
              Padding(
                padding: const EdgeInsets.only(bottom: 8),
                child: Text(
                  'To set a new ${_type == _ChannelType.email ? 'password' : 'token'}, turn on Replace destination and enter the complete destination.',
                  key: const ValueKey('channel-secret-hint'),
                  style: theme.textTheme.bodySmall,
                ),
              ),
            ],
            if (existing == null || _replace) ...[
              if (existing != null)
                Padding(
                  padding: const EdgeInsets.only(bottom: 8),
                  child: Text(
                    'Saved destination settings are not returned. Enter the complete destination.',
                    key: const ValueKey('channel-replace-note'),
                    style: theme.textTheme.bodySmall,
                  ),
                ),
              ..._configFields(),
              if (_type != _ChannelType.webhook) ...[
                _field(
                  key: const ValueKey('channel-secret'),
                  controller: _secret,
                  label: existing == null
                      ? (_type == _ChannelType.email
                            ? 'SMTP password (optional, hidden)'
                            : 'Access token (optional, hidden)')
                      : (_type == _ChannelType.email
                            ? 'New SMTP password (optional)'
                            : 'New access token (optional)'),
                  secret: true,
                ),
                Padding(
                  padding: const EdgeInsets.only(bottom: 10),
                  child: Text(
                    existing != null && existing.hasSecret
                        ? 'Leave blank to remove the saved $secretTitle. It cannot be kept with a new destination.'
                        : 'Stored on your server and never shown again. Leave blank to use no ${_type == _ChannelType.email ? 'password' : 'token'}.',
                    style: theme.textTheme.bodySmall,
                  ),
                ),
              ] else
                Padding(
                  padding: const EdgeInsets.only(bottom: 10),
                  child: Text(
                    existing == null
                        ? 'The webhook signing secret is generated by the server and never shown.'
                        : 'The webhook signing secret stays the same when you replace the destination.',
                    style: theme.textTheme.bodySmall,
                  ),
                ),
            ],
            if (_error != null) ...[
              Semantics(
                liveRegion: true,
                child: Text(
                  _error!,
                  key: const ValueKey('channel-form-error'),
                  style: TextStyle(color: theme.colorScheme.error),
                ),
              ),
              const SizedBox(height: 8),
            ],
            Wrap(
              spacing: 8,
              runSpacing: 8,
              children: [
                FilledButton(
                  key: const ValueKey('channel-submit'),
                  onPressed: _submit,
                  child: Text(
                    existing == null ? 'Add channel' : 'Save changes',
                  ),
                ),
                TextButton(
                  key: const ValueKey('channel-form-cancel'),
                  onPressed: widget.onCancel,
                  child: const Text('Cancel'),
                ),
              ],
            ),
          ],
        ),
      ),
    );
  }
}
