import 'package:flutter/material.dart';

import '../data/live_api.dart';

const _guidanceMax = 4000;

bool _hasControl(String text) =>
    text.runes.any((rune) => rune < 0x20 || (rune >= 0x7f && rune <= 0x9f));

String _countLabel(int value) {
  final digits = '$value';
  final buffer = StringBuffer();
  for (var index = 0; index < digits.length; index++) {
    if (index > 0 && (digits.length - index) % 3 == 0) buffer.write(',');
    buffer.write(digits[index]);
  }
  return buffer.toString();
}

class _Mine {
  const _Mine(this.text, this.from);

  final String text;
  final int from;
}

class _GuidanceItem {
  const _GuidanceItem({
    required this.key,
    required this.name,
    required this.about,
    required this.group,
    required this.version,
    required this.own,
    required this.mine,
  });

  factory _GuidanceItem.fromJson(Json raw) {
    const keys = {'key', 'name', 'about', 'group', 'version', 'own', 'mine'};
    final key = raw['key'];
    final name = raw['name'];
    final about = raw['about'];
    final group = raw['group'];
    final version = raw['version'];
    final own = raw['own'];
    final mineRaw = raw['mine'];
    if (raw.length != keys.length ||
        !keys.every(raw.containsKey) ||
        key is! String ||
        key.isEmpty ||
        key.length > 100 ||
        _hasControl(key) ||
        name is! String ||
        name.trim().isEmpty ||
        about is! String ||
        (group != 'prompts' && group != 'shared') ||
        version is! int ||
        version < 1 ||
        own is! String) {
      throw const FormatException('Invalid writing guidance.');
    }
    _Mine? mine;
    if (mineRaw != null) {
      if (mineRaw is! Json ||
          mineRaw.length != 2 ||
          !mineRaw.containsKey('text') ||
          !mineRaw.containsKey('from')) {
        throw const FormatException('Invalid writing guidance.');
      }
      final text = mineRaw['text'];
      final from = mineRaw['from'];
      if (text is! String ||
          text.trim().isEmpty ||
          text.trim().length > _guidanceMax ||
          from is! int ||
          from < 1) {
        throw const FormatException('Invalid writing guidance.');
      }
      mine = _Mine(text, from);
    }
    return _GuidanceItem(
      key: key,
      name: name,
      about: about,
      group: group,
      version: version,
      own: own,
      mine: mine,
    );
  }

  final String key;
  final String name;
  final String about;
  final String group;
  final String own;
  final int version;
  final _Mine? mine;

  bool get stale => mine != null && mine!.from < version;

  String get saved => mine?.text ?? own;

  String get badge => stale ? 'Default updated' : 'Changed';
}

class _WritingGuidance {
  const _WritingGuidance(this.revision, this.items);

  final String revision;
  final List<_GuidanceItem> items;

  _GuidanceItem? itemFor(String key) {
    for (final item in items) {
      if (item.key == key) return item;
    }
    return null;
  }

  static _WritingGuidance fromJson(Json raw) {
    final revision = raw['revision'];
    final itemsRaw = raw['items'];
    if (raw.length != 2 ||
        !raw.containsKey('revision') ||
        !raw.containsKey('items') ||
        revision is! String ||
        !RegExp(r'^[a-f0-9]{64}$').hasMatch(revision) ||
        itemsRaw is! List ||
        itemsRaw.isEmpty) {
      throw const FormatException('Invalid writing guidance.');
    }
    final items = <_GuidanceItem>[];
    final seen = <String>{};
    for (final row in itemsRaw) {
      if (row is! Json) {
        throw const FormatException('Invalid writing guidance.');
      }
      final item = _GuidanceItem.fromJson(row);
      if (!seen.add(item.key)) {
        throw const FormatException('Invalid writing guidance.');
      }
      items.add(item);
    }
    return _WritingGuidance(revision, List.unmodifiable(items));
  }
}

typedef _Request = ({Json body, String key});

class WritingGuidanceScreen extends StatefulWidget {
  const WritingGuidanceScreen({
    super.key,
    required this.api,
    required this.device,
  });

  final LiveApi api;
  final Device device;

  @override
  State<WritingGuidanceScreen> createState() => _WritingGuidanceScreenState();
}

class _WritingGuidanceScreenState extends State<WritingGuidanceScreen> {
  final _drafts = <String, String>{};
  final _text = TextEditingController();
  _WritingGuidance? _data;
  String? _selected;
  _Request? _pending;
  String? _problem;
  String? _notice;
  bool _busy = false;
  bool _stale = false;

  _GuidanceItem? get _item {
    final data = _data;
    final key = _selected;
    if (data == null || key == null) return null;
    return data.itemFor(key);
  }

  bool get _editable =>
      widget.device.browser &&
      _data != null &&
      _item != null &&
      !_busy &&
      !_stale &&
      _pending == null;

  bool get _canSelect => !_busy && _pending == null && !_stale;

  String get _trimmed => _text.text.trim();

  bool get _tooLong => _trimmed.length > _guidanceMax;

  bool get _dirty {
    final item = _item;
    return item != null && _drafts.containsKey(item.key);
  }

  bool get _canSave => _editable && _dirty && !_tooLong;

  @override
  void initState() {
    super.initState();
    if (widget.device.browser) {
      _load();
    } else {
      _problem = 'Writing guidance is available only in the signed-in web app.';
    }
  }

  @override
  void dispose() {
    _text.dispose();
    super.dispose();
  }

  void _select(String key) {
    if (!_canSelect) return;
    final item = _data?.itemFor(key);
    if (item == null) return;
    setState(() {
      _notice = null;
      _selected = key;
      _text.text = _drafts[key] ?? item.saved;
    });
  }

  void _backToList() {
    if (!_canSelect) return;
    setState(() {
      _notice = null;
      _selected = null;
    });
  }

  void _onTextChanged() {
    final item = _item;
    if (!_editable || item == null) return;
    setState(() {
      _notice = null;
      final raw = _text.text;
      if (raw.trim() == item.saved.trim()) {
        _drafts.remove(item.key);
      } else {
        _drafts[item.key] = raw;
      }
    });
  }

  void _discardDraft() {
    final item = _item;
    if (!_editable || item == null) return;
    setState(() {
      _notice = null;
      _drafts.remove(item.key);
      _text.text = item.saved;
    });
  }

  Future<void> _load({bool keepNotice = false}) async {
    if (_busy || _pending != null || !widget.device.browser) return;
    setState(() {
      _busy = true;
      _problem = null;
      if (!keepNotice) _notice = null;
    });
    try {
      final fresh = _WritingGuidance.fromJson(
        await widget.api.writingGuidance(widget.device),
      );
      if (!mounted) return;
      setState(() {
        _data = fresh;
        _stale = false;
        _drafts.removeWhere((key, raw) {
          final item = fresh.itemFor(key);
          return item == null || raw.trim() == item.saved.trim();
        });
        final item = _selected == null ? null : fresh.itemFor(_selected!);
        if (item == null) {
          _selected = null;
          _text.clear();
        } else {
          _text.text = _drafts[item.key] ?? item.saved;
        }
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _problem = e is LiveError
            ? e.message
            : 'Could not load writing guidance. Check the connection and try again.';
      });
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  Future<void> _reviewAndSave() async {
    final current = _data;
    final item = _item;
    final draft = item == null ? null : _drafts[item.key];
    if (!_canSave || current == null || item == null || draft == null) return;
    final trimmed = draft.trim();
    if (trimmed.length > _guidanceMax || trimmed == item.saved.trim()) return;
    final restores = trimmed.isEmpty || trimmed == item.own.trim();
    final confirmed = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        scrollable: true,
        title: const Text('Save for all profiles?'),
        content: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Text(
              'This guidance for ${item.name} applies to all profiles. '
              'Future requests may send it to your AI provider. Existing documents stay unchanged.',
              key: const ValueKey('guidance-review-scope'),
            ),
            const SizedBox(height: 12),
            Text(
              restores
                  ? "Vitae's own text will be used for ${item.name}."
                  : item.mine == null
                  ? "Vitae's own text → your text"
                  : 'Your saved text → your text',
              key: const ValueKey('guidance-review-effect'),
            ),
            if (item.mine != null) ...[
              const SizedBox(height: 8),
              const Text('Currently saved'),
              Text(item.saved),
            ],
            if (!restores) ...[
              const Text('New guidance'),
              const SizedBox(height: 8),
              Container(
                padding: const EdgeInsets.all(12),
                decoration: BoxDecoration(
                  color: Theme.of(ctx).colorScheme.surfaceContainerHighest,
                  borderRadius: BorderRadius.circular(8),
                ),
                child: Text(
                  trimmed,
                  key: const ValueKey('guidance-review-preview'),
                ),
              ),
            ],
          ],
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(ctx, false),
            child: const Text('Cancel'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(ctx, true),
            child: const Text('Save for all profiles'),
          ),
        ],
      ),
    );
    if (!mounted ||
        confirmed != true ||
        _busy ||
        _stale ||
        _pending != null ||
        _data?.revision != current.revision ||
        _selected != item.key ||
        _drafts[item.key] != draft) {
      return;
    }
    final request = (
      body: <String, dynamic>{
        'revision': current.revision,
        'confirm': true,
        'key': item.key,
        'text': trimmed,
      },
      key: draftKey(),
    );
    setState(() {
      _pending = request;
      _notice = null;
      _problem = null;
    });
    await _send(request);
  }

  Future<void> _reviewRestore() async {
    final current = _data;
    final item = _item;
    if (!_editable || current == null || item == null || item.mine == null) {
      return;
    }
    final hadDraft = _drafts.containsKey(item.key);
    final confirmed = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        scrollable: true,
        title: const Text("Restore Vitae's own text?"),
        content: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Text(
              'Your text for "${item.name}" is replaced by Vitae\'s own, '
              'as this version has it, for all profiles. Anything already written with yours stays as it is.',
              key: const ValueKey('guidance-restore-scope'),
            ),
            const SizedBox(height: 12),
            Text(item.own),
            if (hadDraft) ...[
              const SizedBox(height: 12),
              const Text('Your unsaved edits will be discarded.'),
            ],
          ],
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(ctx, false),
            child: const Text('Cancel'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(ctx, true),
            child: const Text('Restore for all profiles'),
          ),
        ],
      ),
    );
    if (!mounted ||
        confirmed != true ||
        _busy ||
        _stale ||
        _pending != null ||
        _data?.revision != current.revision ||
        _selected != item.key ||
        _item?.mine == null) {
      return;
    }
    final request = (
      body: <String, dynamic>{
        'revision': current.revision,
        'confirm': true,
        'key': item.key,
        'text': '',
      },
      key: draftKey(),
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
        _stale ||
        _pending == null ||
        _pending?.key != request.key) {
      return;
    }
    setState(() {
      _busy = true;
      _problem = null;
      _notice = null;
    });
    try {
      await widget.api.saveWritingGuidance(
        widget.device,
        request.body,
        request.key,
      );
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _busy = false;
        if (e is LiveError &&
            const {400, 401, 403, 404, 409, 413, 422}.contains(e.status)) {
          _pending = null;
          _stale = true;
          _problem = e.status == 409
              ? 'Writing guidance changed elsewhere. Reload to review your changes.'
              : e.message;
        } else {
          _problem =
              'Save unconfirmed. Retry the same guidance or reopen to check.';
        }
      });
      return;
    }
    if (!mounted) return;
    final sentKey = request.body['key'] as String;
    final sentText = (request.body['text'] as String).trim();
    final item = _data?.itemFor(sentKey);
    final restores =
        item != null && (sentText.isEmpty || sentText == item.own.trim());
    setState(() {
      _busy = false;
      _pending = null;
      _stale = false;
      _drafts.remove(sentKey);
      _data = null;
      _notice = restores
          ? "Vitae's own text restored for all profiles."
          : 'Guidance saved for all profiles.';
    });
    await _load(keepNotice: true);
  }

  Future<void> _submit() async {
    final request = _pending;
    if (request != null) {
      await _send(request);
    } else {
      await _reviewAndSave();
    }
  }

  Future<void> _leave() async {
    if (_busy) return;
    final unconfirmed = _pending != null;
    final close = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: Text(
          unconfirmed
              ? 'Leave without confirming?'
              : 'Discard guidance changes?',
        ),
        content: unconfirmed
            ? const Text(
                'Your change may have been saved. Reload before making another edit.',
              )
            : null,
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(ctx, false),
            child: const Text('Stay'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(ctx, true),
            child: Text(unconfirmed ? 'Leave' : 'Discard'),
          ),
        ],
      ),
    );
    if (mounted && close == true) Navigator.pop(context);
  }

  String _comparison(_GuidanceItem item, String trimmed) {
    final own = item.own.trim();
    if (item.mine == null) {
      if (trimmed == own) return " This is Vitae's own text.";
      if (trimmed.isEmpty) return " Empty saves Vitae's own text.";
      return " Vitae's own text is the default.";
    }
    if (trimmed.isEmpty) return " Empty restores Vitae's own text.";
    if (trimmed == own) {
      return " This matches Vitae's own text, so saving restores it.";
    }
    if (trimmed == item.mine!.text.trim()) return ' This is your saved text.';
    return " This is your text, which differs from Vitae's own.";
  }

  Widget _badge(
    String text, {
    Key? key,
    required bool warning,
    bool neutral = false,
  }) {
    final scheme = Theme.of(context).colorScheme;
    final background = warning
        ? scheme.tertiaryContainer
        : neutral
        ? scheme.surfaceContainerHighest
        : scheme.secondaryContainer;
    final foreground = warning
        ? scheme.onTertiaryContainer
        : neutral
        ? scheme.onSurfaceVariant
        : scheme.onSecondaryContainer;
    return Container(
      key: key,
      padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 4),
      decoration: BoxDecoration(
        color: background,
        borderRadius: BorderRadius.circular(20),
      ),
      child: Text(
        text,
        style: Theme.of(
          context,
        ).textTheme.labelSmall?.copyWith(color: foreground),
      ),
    );
  }

  Widget _listView(_WritingGuidance data) {
    final titleStyle = Theme.of(context).textTheme.titleMedium;
    final canSelect = _canSelect;
    final children = <Widget>[];
    for (final group in const ['prompts', 'shared']) {
      final entries = data.items.where((item) => item.group == group).toList();
      if (entries.isEmpty) continue;
      if (children.isNotEmpty) children.add(const SizedBox(height: 16));
      children.add(
        Text(
          group == 'prompts'
              ? 'What it writes'
              : 'Shared: changed once, for every prompt that uses it',
          style: titleStyle,
        ),
      );
      children.add(const SizedBox(height: 4));
      for (final item in entries) {
        children.add(
          Card(
            margin: const EdgeInsets.symmetric(vertical: 4),
            child: ListTile(
              key: ValueKey('guidance-item-${item.key}'),
              enabled: canSelect,
              contentPadding: const EdgeInsets.symmetric(
                horizontal: 16,
                vertical: 4,
              ),
              title: Text(item.name),
              subtitle: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Text(item.about),
                  if (_drafts.containsKey(item.key))
                    const Text('Unsaved edits'),
                  if (item.mine != null)
                    _badge(
                      item.badge,
                      key: ValueKey('guidance-badge-${item.key}'),
                      warning: item.stale,
                    ),
                ],
              ),
              onTap: canSelect ? () => _select(item.key) : null,
              trailing: const Icon(Icons.chevron_right),
            ),
          ),
        );
      }
    }
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: children,
    );
  }

  Widget _editor(_GuidanceItem item) {
    final theme = Theme.of(context);
    final editable = _editable;
    final trimmed = _trimmed;
    final tooLong = trimmed.length > _guidanceMax;
    final dirty = _dirty;
    final helper =
        '${_countLabel(trimmed.length)} of 4,000 characters.${_comparison(item, trimmed)}';
    final label = item.group == 'prompts' ? 'How to write it' : 'What it says';
    final locked = item.group == 'prompts'
        ? 'The output format and source handling rules stay fixed. Review generated text for accuracy.'
        : 'Shared guidance changes wording across tasks. Each task keeps its output format and source handling rules.';
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Align(
          alignment: Alignment.centerLeft,
          child: TextButton.icon(
            key: const ValueKey('guidance-back'),
            onPressed: _canSelect ? _backToList : null,
            icon: const Icon(Icons.arrow_back),
            label: const Text('Back to list'),
          ),
        ),
        const SizedBox(height: 4),
        Text(item.name, style: theme.textTheme.headlineSmall),
        const SizedBox(height: 4),
        Text(
          item.about,
          style: theme.textTheme.bodyMedium?.copyWith(
            color: theme.colorScheme.onSurfaceVariant,
          ),
        ),
        const SizedBox(height: 12),
        Align(
          alignment: Alignment.centerLeft,
          child: _badge(
            item.mine == null ? "Using Vitae's own text" : item.badge,
            key: const ValueKey('guidance-status'),
            warning: item.stale,
            neutral: item.mine == null,
          ),
        ),
        if (item.stale) ...[
          const SizedBox(height: 12),
          Container(
            key: const ValueKey('guidance-stale'),
            padding: const EdgeInsets.all(12),
            decoration: BoxDecoration(
              color: theme.colorScheme.tertiaryContainer,
              borderRadius: BorderRadius.circular(12),
              border: Border.all(color: theme.colorScheme.tertiary),
            ),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                Text(
                  "Vitae's own text for this has changed since you edited it. Yours is still the one in use. This is the new one; Restore default takes it.",
                  style: theme.textTheme.bodySmall?.copyWith(
                    color: theme.colorScheme.onTertiaryContainer,
                  ),
                ),
                const SizedBox(height: 6),
                Text(
                  "Built from version ${item.mine!.from}. Vitae's own is now version ${item.version}.",
                  key: const ValueKey('guidance-stale-version'),
                  style: theme.textTheme.labelSmall?.copyWith(
                    color: theme.colorScheme.onTertiaryContainer,
                  ),
                ),
                const SizedBox(height: 8),
                Container(
                  padding: const EdgeInsets.all(10),
                  decoration: BoxDecoration(
                    color: theme.colorScheme.surface,
                    borderRadius: BorderRadius.circular(8),
                  ),
                  child: Text(
                    item.own,
                    key: const ValueKey('guidance-new-default'),
                  ),
                ),
              ],
            ),
          ),
        ],
        const SizedBox(height: 12),
        TextFormField(
          key: const ValueKey('guidance-text'),
          controller: _text,
          enabled: editable,
          minLines: 8,
          maxLines: 14,
          keyboardType: TextInputType.multiline,
          textCapitalization: TextCapitalization.sentences,
          decoration: InputDecoration(
            labelText: label,
            helperText: helper,
            helperMaxLines: 3,
            errorText: tooLong
                ? 'Too long: keep it to 4,000 characters or fewer.'
                : null,
            errorMaxLines: 3,
            border: const OutlineInputBorder(),
          ),
          onChanged: (_) => _onTextChanged(),
        ),
        const SizedBox(height: 8),
        Wrap(
          spacing: 8,
          runSpacing: 8,
          crossAxisAlignment: WrapCrossAlignment.center,
          children: [
            if (dirty)
              TextButton(
                key: const ValueKey('guidance-discard'),
                onPressed: editable ? _discardDraft : null,
                child: const Text('Discard my edits'),
              ),
            OutlinedButton(
              key: const ValueKey('guidance-restore'),
              onPressed: editable && item.mine != null ? _reviewRestore : null,
              child: const Text('Restore default'),
            ),
          ],
        ),
        const SizedBox(height: 16),
        Container(
          key: const ValueKey('guidance-locked'),
          padding: const EdgeInsets.all(12),
          decoration: BoxDecoration(
            color: theme.colorScheme.surfaceContainerHighest,
            borderRadius: BorderRadius.circular(12),
          ),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Row(
                children: [
                  Icon(
                    Icons.lock_outline,
                    size: 16,
                    color: theme.colorScheme.onSurfaceVariant,
                  ),
                  const SizedBox(width: 6),
                  Flexible(
                    child: Text(
                      'Locked safeguards',
                      style: theme.textTheme.titleSmall,
                    ),
                  ),
                ],
              ),
              const SizedBox(height: 6),
              Text(locked, style: theme.textTheme.bodySmall),
            ],
          ),
        ),
      ],
    );
  }

  @override
  Widget build(BuildContext context) {
    final data = _data;
    final item = _item;
    final canRetry =
        widget.device.browser && data != null && _pending != null && !_busy;
    final canReview = _canSave;
    final errorStyle = TextStyle(color: Theme.of(context).colorScheme.error);

    return PopScope<void>(
      canPop: !_busy && _pending == null && _drafts.isEmpty,
      onPopInvokedWithResult: (didPop, _) {
        if (!didPop && !_busy) _leave();
      },
      child: Scaffold(
        appBar: AppBar(
          title: const Text('Writing guidance'),
          actions: [
            IconButton(
              tooltip: 'Reload writing guidance',
              onPressed: _busy || _pending != null || !widget.device.browser
                  ? null
                  : () {
                      _load();
                    },
              icon: const Icon(Icons.refresh),
            ),
          ],
        ),
        bottomNavigationBar: item == null
            ? null
            : SafeArea(
                minimum: const EdgeInsets.all(16),
                child: FilledButton(
                  key: const ValueKey('guidance-submit'),
                  onPressed: _busy || !(canRetry || canReview) ? null : _submit,
                  child: Text(
                    _pending == null
                        ? 'Review and save'
                        : 'Retry same guidance',
                  ),
                ),
              ),
        body: SafeArea(
          child: ListView(
            key: ValueKey(_selected),
            padding: const EdgeInsets.all(20),
            children: [
              if (_busy) const LinearProgressIndicator(),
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
              if (data == null && _busy)
                const Padding(
                  padding: EdgeInsets.symmetric(vertical: 24),
                  child: Text('Loading writing guidance…'),
                ),
              if (data != null) ...[
                const Text(
                  'Guidance applies to future writing across all profiles. Keep private details and credentials out of it.',
                ),
                const SizedBox(height: 16),
                if (item == null) _listView(data) else _editor(item),
                const SizedBox(height: 16),
              ],
              if (!_busy && widget.device.browser && (data == null || _stale))
                OutlinedButton(
                  key: const ValueKey('guidance-reload'),
                  onPressed: () {
                    _load();
                  },
                  child: const Text('Reload guidance'),
                ),
            ],
          ),
        ),
      ),
    );
  }
}
