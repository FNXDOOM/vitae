import 'package:flutter/material.dart';

import '../data/live_api.dart';
import 'entry_order_dialog.dart';
import 'experience_skills.dart';

typedef _RoleRequest = ({Json body, String key});

class ProfileExperienceScreen extends StatefulWidget {
  const ProfileExperienceScreen({
    super.key,
    required this.api,
    required this.device,
    required this.profile,
    required this.writable,
    this.canManage = false,
    this.readOrder = false,
    this.canOrder = false,
    this.canLinkSkills = false,
  });

  final LiveApi api;
  final Device device;
  final String profile;
  final bool writable;
  final bool canManage, canLinkSkills, readOrder, canOrder;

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
  EntryOrder? order;
  String? error;
  bool busy = false;
  bool stale = false;
  _RoleRequest? pending, removed;
  bool get manage => widget.writable && widget.canManage;
  bool get ready => manage && clean;
  bool get clean =>
      drafts != null && !busy && !stale && !hasLocalWork && pending == null;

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

  Future<({List<ProfileExperience> items, EntryOrder? order})>
  _fetchAll() async {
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
      if (next == null) break;
      if (!cursors.add(next)) {
        throw const FormatException('Experience pagination repeated a cursor.');
      }
      after = next;
    }
    final savedOrder = widget.readOrder
        ? await widget.api.applyEntryOrder<ProfileExperience>(
            widget.device,
            widget.profile,
            'experience',
            result,
            id: (row) => row.id,
            revision: (row) => row.revision,
          )
        : null;
    return (items: result, order: savedOrder);
  }

  Future<void> load({String? showFirst}) async {
    if (busy) return;
    setState(() {
      busy = true;
      error = null;
    });
    try {
      final page = await _fetchAll();
      final items = page.items;
      if (!mounted) return;
      if (showFirst != null) {
        final index = items.indexWhere((item) => item.id == showFirst);
        if (index < 0) {
          throw const FormatException('Created role is unavailable.');
        }
        if (page.order == null) {
          items.insert(0, items.removeAt(index));
        } else if (index > 0) {
          ScaffoldMessenger.of(context).showSnackBar(
            SnackBar(content: Text('New role added at position ${index + 1}.')),
          );
        }
      }
      final nextDrafts = _newDrafts(items);
      setState(() {
        // A reload after a lost reply must not repeat a deletion. Keep the
        // original request for Undo; the server still requires its receipt.
        bool present(_RoleRequest request) =>
            items.any((item) => item.id == request.body['entry']['id']);
        final request = pending;
        if (request != null &&
            request.body['action'] == 'REMOVE' &&
            !present(request)) {
          removed = request;
        }
        if (removed != null && present(removed!)) removed = null;
        _disposeDrafts(entries);
        drafts = nextDrafts;
        order = page.order;
        stale = false;
        pending = null;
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

  Future<void> _orderEntries() async {
    final current = order;
    if (!clean || current == null || !widget.canOrder || !widget.writable) {
      return;
    }
    final ids = await showDialog<List<String>>(
      context: context,
      builder: (_) => EntryOrderDialog(
        manual: current.manual,
        labels: {
          for (final draft in entries)
            draft.entry.id: [
              draft.entry.role.isEmpty ? 'Untitled role' : draft.entry.role,
              if (draft.entry.company.isNotEmpty) draft.entry.company,
              if (draft.entry.startYear != null) draft.entry.startYear,
              if (draft.entry.volunteering) 'Volunteer',
            ].join(' · '),
        },
      ),
    );
    if (mounted && clean && ids != null && identical(current, order)) {
      await _sendRole((body: current.change(ids), key: draftKey()));
    }
  }

  Future<void> _sendRole(_RoleRequest request) async {
    final ordering = request.body.containsKey('order');
    final permitted = ordering
        ? widget.writable && widget.canOrder && order != null
        : manage;
    if (!permitted ||
        busy ||
        hasLocalWork ||
        (pending != null && pending != request)) {
      return;
    }
    final action = request.body['action'];
    if ((action == 'ATTACH' || action == 'LINK') && !widget.canLinkSkills) {
      return;
    }
    setState(() {
      busy = true;
      error = null;
    });
    String? created;
    try {
      if (ordering) {
        await widget.api.changeEntryOrder(
          widget.device,
          widget.profile,
          'experience',
          request.body,
          request.key,
        );
      } else {
        created = await widget.api.manageExperience(
          widget.device,
          widget.profile,
          request.body,
          request.key,
        );
      }
    } catch (e) {
      if (!mounted) return;
      setState(() {
        busy = false;
        stale = true;
        if (e is LiveError && e.status >= 400 && e.status < 500) {
          pending = null;
          error = e.message;
        } else {
          pending = request;
          error =
              'Change unconfirmed. Retry the same request or reload to check.';
        }
      });
      return;
    }
    if (!mounted) return;
    setState(() {
      busy = false;
      stale = true;
      pending = null;
      if (action == 'REMOVE') removed = request;
      if (action == 'RESTORE') removed = null;
    });
    await load(showFirst: created);
    if (mounted && !stale && (action == 'LINK' || action == 'ATTACH')) {
      ScaffoldMessenger.of(
        context,
      ).showSnackBar(const SnackBar(content: Text('Role skills updated.')));
    }
  }

  Future<void> _manageRole(ProfileExperience entry, String action) async {
    if (!ready) return;
    if (action == 'VOLUNTEER') {
      await _sendRole((
        body: {
          'action': action,
          'id': entry.id,
          'revision': entry.revision,
          'volunteering': !entry.volunteering,
        },
        key: draftKey(),
      ));
      return;
    }
    setState(() {
      busy = true;
      error = null;
    });
    late final ExperienceDetails details;
    try {
      details = await widget.api.experienceDetails(
        widget.device,
        widget.profile,
        entry,
      );
    } catch (e) {
      if (!mounted) return;
      setState(() {
        busy = false;
        stale = true;
        error = e is LiveError
            ? e.message
            : 'Could not check this role. Reload before trying again.';
      });
      return;
    }
    if (!mounted) return;
    setState(() => busy = false);
    Json? body;
    if (action == 'REMOVE') {
      final confirm = await showDialog<bool>(
        context: context,
        builder: (context) => AlertDialog(
          title: const Text('Remove this role?'),
          content: Text(
            'This removes the role and its ${details.skillIds.length} skill links. Skills stay in your profile. You can undo the last removal while this screen is open.',
          ),
          actions: [
            TextButton(
              onPressed: () => Navigator.pop(context, false),
              child: const Text('Cancel'),
            ),
            FilledButton(
              onPressed: () => Navigator.pop(context, true),
              child: const Text('Remove role'),
            ),
          ],
        ),
      );
      if (confirm != true) return;
      body = {
        'action': 'REMOVE',
        'entry': {
          ...details.entry.toSaveJson(),
          'volunteering': details.entry.volunteering,
        },
        'skillIds': details.skillIds,
      };
    } else if (widget.canLinkSkills) {
      final change = await showDialog<Json>(
        context: context,
        builder: (_) => EntrySkillsDialog(
          title: 'Role skills',
          skills: details.skills,
          skillIds: details.skillIds,
        ),
      );
      if (change != null) {
        body = {
          ...change,
          'id': details.entry.id,
          'revision': details.entry.revision,
          'skillIds': details.skillIds,
        };
      }
    }
    if (mounted && ready && body != null) {
      await _sendRole((body: body, key: draftKey()));
    }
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
      final page = await _fetchAll();
      final freshItems = page.items;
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
        order = page.order;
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
              Row(
                children: [
                  Expanded(
                    child: Text(
                      roleLabel,
                      style: Theme.of(context).textTheme.titleLarge,
                    ),
                  ),
                  if (manage)
                    PopupMenuButton<String>(
                      tooltip: 'Manage role',
                      enabled: ready,
                      onSelected: (action) => _manageRole(draft.entry, action),
                      itemBuilder: (_) => [
                        PopupMenuItem(
                          value: 'VOLUNTEER',
                          child: Text(
                            draft.entry.volunteering
                                ? 'Move to work experience'
                                : 'Move to volunteering',
                          ),
                        ),
                        if (widget.canLinkSkills)
                          const PopupMenuItem(
                            value: 'SKILLS',
                            child: Text('Manage skills'),
                          ),
                        const PopupMenuItem(
                          value: 'REMOVE',
                          child: Text('Remove role'),
                        ),
                      ],
                    ),
                ],
              ),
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
          if (manage)
            PopupMenuButton<bool>(
              tooltip: 'Add role',
              icon: const Icon(Icons.add),
              enabled: ready,
              onSelected: (volunteer) {
                if (ready) {
                  _sendRole((
                    body: {'action': 'CREATE', 'volunteering': volunteer},
                    key: draftKey(),
                  ));
                }
              },
              itemBuilder: (_) => const [
                PopupMenuItem(value: false, child: Text('Add work experience')),
                PopupMenuItem(value: true, child: Text('Add volunteer role')),
              ],
            ),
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
            if (removed case final deletion? when manage)
              ListTile(
                title: const Text('Role removed.'),
                trailing: TextButton(
                  onPressed: ready
                      ? () => _sendRole((
                          body: {...deletion.body, 'action': 'RESTORE'},
                          key: deletion.key,
                        ))
                      : null,
                  child: const Text('Undo'),
                ),
              ),
            if (error != null)
              Padding(
                padding: const EdgeInsets.fromLTRB(16, 12, 16, 4),
                child: Column(
                  children: [
                    Text(error!),
                    if (pending case final request?)
                      TextButton(
                        onPressed: busy ? null : () => _sendRole(request),
                        child: const Text('Retry change'),
                      ),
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
                      key: ValueKey(entries.firstOrNull?.entry.id),
                      padding: const EdgeInsets.all(16),
                      children: [
                        if (order case final current?)
                          EntryOrderControls(
                            manual: current.manual,
                            canChange:
                                widget.writable &&
                                widget.canOrder &&
                                (entries.isNotEmpty || current.manual),
                            onChange: clean ? _orderEntries : null,
                          )
                        else if (widget.readOrder && entries.length > 1000)
                          const Text(
                            'Use the web editor to order more than 1,000 entries.',
                          ),
                        if (widget.writable && entries.isNotEmpty)
                          Text(
                            (manage || widget.canOrder) && hasLocalWork
                                ? 'Save edits before managing roles.'
                                : 'Save each entry separately.',
                          ),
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
