import 'package:flutter/material.dart';

import '../data/live_api.dart';

class ProfileExperienceScreen extends StatefulWidget {
  const ProfileExperienceScreen({
    super.key,
    required this.api,
    required this.device,
    required this.profile,
    required this.writable,
  });

  final LiveApi api;
  final Device device;
  final String profile;
  final bool writable;

  @override
  State<ProfileExperienceScreen> createState() => _ProfileExperienceState();
}

class _ExperienceDraft {
  _ExperienceDraft(this.entry)
    : role = TextEditingController(text: entry.role),
      company = TextEditingController(text: entry.company),
      location = TextEditingController(text: entry.location),
      descriptor = TextEditingController(text: entry.descriptor),
      bullets = TextEditingController(text: entry.bullets),
      startYear = TextEditingController(
        text: entry.startYear?.toString() ?? '',
      ),
      startMonth = TextEditingController(
        text: entry.startMonth?.toString() ?? '',
      ),
      endYear = TextEditingController(text: entry.endYear?.toString() ?? ''),
      endMonth = TextEditingController(text: entry.endMonth?.toString() ?? ''),
      current = entry.current;

  ProfileExperience entry;
  final GlobalKey<FormState> formKey = GlobalKey<FormState>();
  final TextEditingController role;
  final TextEditingController company;
  final TextEditingController location;
  final TextEditingController descriptor;
  final TextEditingController bullets;
  final TextEditingController startYear;
  final TextEditingController startMonth;
  final TextEditingController endYear;
  final TextEditingController endMonth;
  bool current;
  String? error;
  String? retryKey;
  ProfileExperience? retryEntry;

  bool get hasChanges =>
      role.text != entry.role ||
      company.text != entry.company ||
      location.text != entry.location ||
      descriptor.text != entry.descriptor ||
      bullets.text != entry.bullets ||
      startYear.text != (entry.startYear?.toString() ?? '') ||
      startMonth.text != (entry.startMonth?.toString() ?? '') ||
      endYear.text != (entry.endYear?.toString() ?? '') ||
      endMonth.text != (entry.endMonth?.toString() ?? '') ||
      current != entry.current;

  bool get hasPendingWork => hasChanges || retryKey != null;

  ProfileExperience toEntry() {
    int? date(TextEditingController controller) =>
        controller.text.isEmpty ? null : int.parse(controller.text);

    return ProfileExperience(
      id: entry.id,
      revision: entry.revision,
      volunteering: entry.volunteering,
      role: role.text,
      company: company.text,
      location: location.text,
      descriptor: descriptor.text,
      bullets: bullets.text,
      startYear: date(startYear),
      startMonth: date(startMonth),
      endYear: date(endYear),
      endMonth: date(endMonth),
      current: current,
    );
  }

  void dispose() {
    role.dispose();
    company.dispose();
    location.dispose();
    descriptor.dispose();
    bullets.dispose();
    startYear.dispose();
    startMonth.dispose();
    endYear.dispose();
    endMonth.dispose();
  }
}

class _ProfileExperienceState extends State<ProfileExperienceScreen> {
  List<_ExperienceDraft>? drafts;
  String? error;
  bool busy = false;
  bool stale = false;

  List<_ExperienceDraft> get entries => drafts ?? const <_ExperienceDraft>[];

  bool get hasLocalWork => entries.any((draft) => draft.hasPendingWork);

  @override
  void initState() {
    super.initState();
    load();
  }

  @override
  void dispose() {
    _disposeDrafts(entries);
    super.dispose();
  }

  List<_ExperienceDraft> _newDrafts(List<ProfileExperience> items) =>
      items.map(_ExperienceDraft.new).toList();

  void _disposeDrafts(Iterable<_ExperienceDraft> items) {
    for (final item in items) {
      item.dispose();
    }
  }

  void _disposeReplaced(
    Iterable<_ExperienceDraft> oldItems,
    Iterable<_ExperienceDraft> newItems,
  ) {
    final retained = newItems.toSet();
    for (final item in oldItems) {
      if (!retained.contains(item)) item.dispose();
    }
  }

  Future<List<ProfileExperience>> _fetchAll() async {
    final result = <ProfileExperience>[];
    final ids = <String>{};
    final cursors = <String>{};
    String? after;
    while (true) {
      final page = await widget.api.experiences(
        widget.device,
        widget.profile,
        after: after,
      );
      for (final item in page.items) {
        if (!ids.add(item.id)) {
          throw const FormatException('Duplicate experience entry.');
        }
        result.add(item);
      }
      final next = page.next;
      if (next == null) return result;
      if (!cursors.add(next)) {
        throw const FormatException('Experience pagination repeated a cursor.');
      }
      after = next;
    }
  }

  Future<void> load() async {
    if (busy) return;
    setState(() {
      busy = true;
      error = null;
    });
    try {
      final items = await _fetchAll();
      if (!mounted) return;
      final nextDrafts = _newDrafts(items);
      setState(() {
        _disposeDrafts(entries);
        drafts = nextDrafts;
        stale = false;
        error = null;
        busy = false;
      });
    } catch (_) {
      if (!mounted) return;
      setState(() {
        error = 'Could not load experience. Check the connection and reload.';
        busy = false;
      });
    }
  }

  Future<bool> _confirmReload() async =>
      await showDialog<bool>(
        context: context,
        builder: (context) => AlertDialog(
          title: const Text('Discard local edits?'),
          content: const Text(
            'Reload the saved experience entries from the server.',
          ),
          actions: [
            TextButton(
              onPressed: () => Navigator.pop(context, false),
              child: const Text('Cancel'),
            ),
            FilledButton(
              onPressed: () => Navigator.pop(context, true),
              child: const Text('Reload'),
            ),
          ],
        ),
      ) ??
      false;

  Future<void> reload() async {
    if (busy) return;
    if (hasLocalWork && (!await _confirmReload() || !mounted)) return;
    await load();
  }

  Future<void> save(_ExperienceDraft draft) async {
    if (busy || stale || !widget.writable) return;
    final retrying = draft.retryKey != null && draft.retryEntry != null;
    if (!retrying && !draft.formKey.currentState!.validate()) return;
    if (!retrying && !draft.hasChanges) return;

    final submission = draft.retryEntry ?? draft.toEntry();
    final key = draft.retryKey ?? draftKey();
    setState(() {
      busy = true;
      error = null;
      draft.error = null;
    });
    try {
      await widget.api.saveExperience(
        widget.device,
        widget.profile,
        submission,
        key,
      );
    } catch (e) {
      if (!mounted) return;
      setState(() {
        busy = false;
        if (e is LiveError && e.status >= 400 && e.status < 500) {
          draft.retryKey = null;
          draft.retryEntry = null;
          if (e.status == 409) {
            stale = true;
            error =
                'Experience changed elsewhere. Copy edits before reloading.';
          } else {
            draft.error = e.message;
          }
        } else {
          draft.retryKey = key;
          draft.retryEntry = submission;
          draft.error =
              'Save unconfirmed. Retry the same changes or reload to check.';
        }
      });
      return;
    }

    if (!mounted) return;
    setState(() {
      draft.entry = submission;
      draft.retryKey = null;
      draft.retryEntry = null;
      busy = true;
      stale = true;
    });
    await _refreshAfterSave(draft.entry.id);
  }

  Future<void> _refreshAfterSave(String savedId) async {
    try {
      final freshItems = await _fetchAll();
      if (!freshItems.any((item) => item.id == savedId)) {
        throw const FormatException('Saved experience entry was not returned.');
      }
      if (!mounted) return;

      final oldDrafts = entries;
      final oldById = {for (final draft in oldDrafts) draft.entry.id: draft};
      final freshIds = freshItems.map((item) => item.id).toSet();
      final nextDrafts = <_ExperienceDraft>[];
      var conflict = false;

      for (final item in freshItems) {
        final old = oldById[item.id];
        if (item.id == savedId || old == null) {
          nextDrafts.add(_ExperienceDraft(item));
        } else if (old.hasPendingWork) {
          if (old.entry.revision != item.revision) conflict = true;
          nextDrafts.add(old);
        } else {
          nextDrafts.add(_ExperienceDraft(item));
        }
      }
      for (final old in oldDrafts) {
        if (!freshIds.contains(old.entry.id) && old.hasPendingWork) {
          nextDrafts.add(old);
          conflict = true;
        }
      }

      setState(() {
        _disposeReplaced(oldDrafts, nextDrafts);
        drafts = nextDrafts;
        busy = false;
        stale = conflict;
        error = conflict
            ? 'Another experience entry changed. Copy edits before reloading.'
            : null;
      });
    } catch (_) {
      if (!mounted) return;
      setState(() {
        busy = false;
        stale = true;
        error =
            'Saved, but the latest experience revisions could not be loaded. Reload before editing again.';
      });
    }
  }

  String? _dateError(String? value, int minimum, int maximum) {
    final text = value ?? '';
    if (text.isEmpty) return null;
    if (!RegExp(r'^\d+$').hasMatch(text)) return 'Enter a whole number.';
    final number = int.tryParse(text);
    if (number == null || number < minimum || number > maximum) {
      return 'Use a value from $minimum to $maximum.';
    }
    return null;
  }

  Widget _field(
    _ExperienceDraft draft,
    String name,
    String label,
    TextEditingController controller,
    int maximum, {
    bool multiline = false,
  }) => Padding(
    padding: const EdgeInsets.only(bottom: 12),
    child: TextFormField(
      key: ValueKey('experience-${draft.entry.id}-$name'),
      controller: controller,
      readOnly: !widget.writable || busy || stale || draft.retryKey != null,
      minLines: multiline ? 3 : 1,
      maxLines: multiline ? null : 1,
      decoration: InputDecoration(labelText: label),
      onChanged: (_) => setState(() {}),
      validator: (value) =>
          (value ?? '').length > maximum ? 'Maximum $maximum characters' : null,
    ),
  );

  Widget _dateField(
    _ExperienceDraft draft,
    String name,
    String label,
    TextEditingController controller,
    int minimum,
    int maximum,
  ) => Expanded(
    child: TextFormField(
      key: ValueKey('experience-${draft.entry.id}-$name'),
      controller: controller,
      readOnly: !widget.writable || busy || stale || draft.retryKey != null,
      keyboardType: TextInputType.number,
      decoration: InputDecoration(labelText: label),
      onChanged: (_) => setState(() {}),
      validator: (value) => _dateError(value, minimum, maximum),
    ),
  );

  Widget _entryCard(_ExperienceDraft draft) {
    final editable =
        widget.writable && !busy && !stale && draft.retryKey == null;
    final roleLabel = draft.role.text.isEmpty
        ? 'Experience entry'
        : draft.role.text;
    final companyLabel = draft.company.text;
    return Card(
      key: ValueKey('experience-card-${draft.entry.id}'),
      margin: const EdgeInsets.only(bottom: 16),
      child: Padding(
        padding: const EdgeInsets.all(16),
        child: Form(
          key: draft.formKey,
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Text(roleLabel, style: Theme.of(context).textTheme.titleLarge),
              if (companyLabel.isNotEmpty) Text(companyLabel),
              const SizedBox(height: 12),
              _field(draft, 'role', 'Role', draft.role, 200),
              _field(draft, 'company', 'Company', draft.company, 200),
              _field(draft, 'location', 'Location', draft.location, 200),
              _field(
                draft,
                'descriptor',
                'Descriptor',
                draft.descriptor,
                300,
                multiline: true,
              ),
              _field(
                draft,
                'bullets',
                'Bullets (one per line)',
                draft.bullets,
                10000,
                multiline: true,
              ),
              Row(
                children: [
                  _dateField(
                    draft,
                    'start-year',
                    'Start year',
                    draft.startYear,
                    1900,
                    2100,
                  ),
                  const SizedBox(width: 12),
                  _dateField(
                    draft,
                    'start-month',
                    'Start month',
                    draft.startMonth,
                    1,
                    12,
                  ),
                ],
              ),
              Row(
                children: [
                  _dateField(
                    draft,
                    'end-year',
                    'End year',
                    draft.endYear,
                    1900,
                    2100,
                  ),
                  const SizedBox(width: 12),
                  _dateField(
                    draft,
                    'end-month',
                    'End month',
                    draft.endMonth,
                    1,
                    12,
                  ),
                ],
              ),
              SwitchListTile(
                contentPadding: EdgeInsets.zero,
                title: const Text('Current role'),
                value: draft.current,
                onChanged: editable
                    ? (value) => setState(() => draft.current = value)
                    : null,
              ),
              ListTile(
                contentPadding: EdgeInsets.zero,
                title: const Text('Volunteering'),
                subtitle: Text(draft.entry.volunteering ? 'Yes' : 'No'),
              ),
              if (draft.error != null)
                Padding(
                  padding: const EdgeInsets.only(bottom: 8),
                  child: Text(draft.error!),
                ),
              if (widget.writable)
                Align(
                  alignment: Alignment.centerRight,
                  child: FilledButton(
                    key: ValueKey('experience-save-${draft.entry.id}'),
                    onPressed:
                        busy ||
                            stale ||
                            (draft.retryKey == null && !draft.hasChanges)
                        ? null
                        : () => save(draft),
                    child: Text(draft.retryKey == null ? 'Save' : 'Retry save'),
                  ),
                ),
            ],
          ),
        ),
      ),
    );
  }

  @override
  Widget build(BuildContext context) => PopScope<void>(
    canPop: !busy,
    child: Scaffold(
      appBar: AppBar(
        title: const Text('Experience'),
        actions: [
          IconButton(
            tooltip: 'Reload experience',
            onPressed: busy ? null : reload,
            icon: const Icon(Icons.refresh),
          ),
        ],
      ),
      body: SafeArea(
        child: Column(
          children: [
            if (busy) const LinearProgressIndicator(),
            if (error != null)
              Padding(
                padding: const EdgeInsets.fromLTRB(16, 12, 16, 4),
                child: Column(
                  children: [
                    Text(error!),
                    TextButton(
                      onPressed: busy ? null : reload,
                      child: const Text('Reload profile'),
                    ),
                  ],
                ),
              ),
            Expanded(
              child: drafts == null
                  ? const SizedBox.shrink()
                  : ListView(
                      padding: const EdgeInsets.all(16),
                      children: [
                        if (widget.writable && entries.isNotEmpty)
                          const Text('Save each entry separately.'),
                        const SizedBox(height: 16),
                        if (entries.isEmpty)
                          const Text('No experience entries saved.'),
                        for (final draft in entries) _entryCard(draft),
                      ],
                    ),
            ),
          ],
        ),
      ),
    ),
  );
}
