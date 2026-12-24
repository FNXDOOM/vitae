import 'dart:convert';
import 'package:flutter/material.dart';
import '../data/live_api.dart';

class ProfileBasicsScreen extends StatefulWidget {
  const ProfileBasicsScreen({
    super.key,
    required this.api,
    required this.device,
    required this.profile,
    required this.name,
    required this.writable,
  });
  final LiveApi api;
  final Device device;
  final String profile, name;
  final bool writable;
  @override
  State<ProfileBasicsScreen> createState() => _BasicsState();
}

class _BasicsState extends State<ProfileBasicsScreen> {
  static const labels = {
    'headline': ('Headline', 300),
    'summary': ('Summary', 5000),
    'name': ('Name', 200),
    'email': ('Email', 320),
    'phone': ('Phone', 60),
    'dob': ('Date of birth (YYYY-MM-DD)', 10),
    'address': ('Address', 300),
    'city': ('City', 120),
    'country': ('Country', 120),
    'label': ('Link label', 40),
    'url': ('Link address', 500),
  };
  final form = GlobalKey<FormState>();
  Json original = {}, draft = {};
  String revision = '';
  String? error, retryKey;
  bool busy = false, stale = false;
  bool get editable => widget.writable && !busy && !stale && retryKey == null;
  List get links => draft['links'] as List;
  Json get changes => {
    for (final entry in draft.entries)
      if (jsonEncode(entry.value) != jsonEncode(original[entry.key]))
        entry.key: entry.value,
  };

  @override
  void initState() {
    super.initState();
    load();
  }

  Future<void> load() async {
    setState(() {
      busy = true;
      error = null;
    });
    try {
      final result = await widget.api.basics(widget.device, widget.profile);
      if (!mounted) return;
      original = result.fields;
      draft = jsonDecode(jsonEncode(original)) as Json;
      revision = result.revision;
      stale = false;
      retryKey = null;
    } catch (_) {
      error = 'Could not load profile basics.';
    } finally {
      if (mounted) setState(() => busy = false);
    }
  }

  Future<bool> confirm(String title, String message, String action) async =>
      await showDialog<bool>(
        context: context,
        builder: (context) => AlertDialog(
          title: Text(title),
          content: Text(message),
          actions: [
            TextButton(
              onPressed: () => Navigator.pop(context, false),
              child: const Text('Cancel'),
            ),
            FilledButton(
              onPressed: () => Navigator.pop(context, true),
              child: Text(action),
            ),
          ],
        ),
      ) ??
      false;

  Future<void> save() async {
    if (busy || stale || !widget.writable || !form.currentState!.validate()) {
      return;
    }
    final patch = changes;
    if (patch.isEmpty) return;
    final shared = patch.keys
        .where((k) => k != 'headline' && k != 'summary')
        .toList();
    if (shared.isNotEmpty && retryKey == null) {
      final names = shared
          .map((k) => labels[k]?.$1 ?? (k == 'links' ? 'Links' : 'Show age'))
          .join(', ');
      if (!await confirm(
            'Update all profiles?',
            'These changes apply to every profile: $names.',
            'Update all',
          ) ||
          !mounted) {
        return;
      }
    }
    final key = retryKey ?? draftKey();
    setState(() {
      busy = true;
      error = null;
    });
    try {
      await widget.api.saveBasics(
        widget.device,
        widget.profile,
        revision,
        patch,
        shared.isNotEmpty,
        key,
      );
      if (mounted) Navigator.pop(context);
    } catch (e) {
      if (!mounted) return;
      setState(() {
        busy = false;
        if (e is LiveError && e.status >= 400 && e.status < 500) {
          retryKey = null;
          stale = e.status == 409;
          error = stale
              ? 'Profile changed. Copy your edits below before reloading.'
              : e.message;
        } else {
          retryKey = key;
          error =
              'Save unconfirmed. Retry the same changes or reload to check.';
        }
      });
    }
  }

  Widget field(Json row, String key) {
    final (label, limit) = labels[key]!;
    return Padding(
      padding: const EdgeInsets.only(bottom: 14),
      child: TextFormField(
        initialValue: row[key] as String,
        readOnly: !editable,
        minLines: key == 'summary' ? 3 : 1,
        maxLines: key == 'summary' ? null : 1,
        decoration: InputDecoration(labelText: label),
        onChanged: (value) => setState(() => row[key] = value),
        validator: (input) {
          final text = input ?? '';
          if (text.length > limit) return 'Maximum $limit characters';
          if (key == 'dob' && text.isNotEmpty) {
            final date = DateTime.tryParse('${text}T00:00:00Z');
            if (date == null ||
                date.toIso8601String().split('T').first != text) {
              return 'Enter a date as YYYY-MM-DD';
            }
          }
          if (key == 'url' && text.trim().isEmpty) {
            return 'Enter an address or remove this link';
          }
          return null;
        },
      ),
    );
  }

  @override
  Widget build(BuildContext context) => PopScope<void>(
    canPop: !busy || draft.isEmpty,
    child: Scaffold(
      appBar: AppBar(
        title: Text('Basics · ${widget.name}'),
        actions: [
          if (widget.writable && draft.isNotEmpty)
            TextButton(
              onPressed: busy || stale || changes.isEmpty ? null : save,
              child: Text(retryKey == null ? 'Save' : 'Retry save'),
            ),
        ],
      ),
      body: SafeArea(
        child: Column(
          children: [
            if (busy) const LinearProgressIndicator(),
            if (error != null)
              Padding(
                padding: const EdgeInsets.all(12),
                child: Column(
                  children: [
                    Text(error!),
                    if (stale || retryKey != null || draft.isEmpty)
                      TextButton(
                        onPressed: () async {
                          if (draft.isEmpty ||
                              await confirm(
                                'Discard local edits?',
                                'Reload the saved profile from the server.',
                                'Reload',
                              )) {
                            if (mounted) await load();
                          }
                        },
                        child: const Text('Reload profile'),
                      ),
                  ],
                ),
              ),
            if (draft.isNotEmpty)
              Expanded(
                child: SingleChildScrollView(
                  padding: const EdgeInsets.all(20),
                  child: Form(
                    key: form,
                    child: Column(
                      key: ObjectKey(draft),
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Text(
                          'Only ${widget.name}',
                          style: Theme.of(context).textTheme.titleMedium,
                        ),
                        field(draft, 'headline'),
                        field(draft, 'summary'),
                        Text(
                          'Shared across all profiles',
                          style: Theme.of(context).textTheme.titleMedium,
                        ),
                        for (final k in [
                          'name',
                          'email',
                          'phone',
                          'dob',
                          'address',
                          'city',
                          'country',
                        ])
                          field(draft, k),
                        SwitchListTile(
                          contentPadding: EdgeInsets.zero,
                          title: const Text('Show age on resumes'),
                          value: draft['showAge'] as bool,
                          onChanged: editable
                              ? (v) => setState(() => draft['showAge'] = v)
                              : null,
                        ),
                        Text(
                          'Links',
                          style: Theme.of(context).textTheme.titleMedium,
                        ),
                        for (final link in links.cast<Json>())
                          Column(
                            key: ObjectKey(link),
                            children: [
                              field(link, 'label'),
                              field(link, 'url'),
                              if (editable)
                                TextButton(
                                  onPressed: () =>
                                      setState(() => links.remove(link)),
                                  child: const Text('Remove link'),
                                ),
                            ],
                          ),
                        if (editable && links.length < 8)
                          TextButton.icon(
                            icon: const Icon(Icons.add),
                            label: const Text('Add link'),
                            onPressed: () => setState(
                              () => links.add(<String, dynamic>{
                                'label': '',
                                'url': '',
                              }),
                            ),
                          ),
                      ],
                    ),
                  ),
                ),
              ),
          ],
        ),
      ),
    ),
  );
}
