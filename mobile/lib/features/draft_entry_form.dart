import 'package:flutter/material.dart';
import '../data/live_api.dart';
import 'draft_sync.dart';

class DraftEntryForm extends StatefulWidget {
  const DraftEntryForm({
    super.key,
    required this.choice,
    this.skills,
    this.sent = false,
  });
  final bool sent;
  final DraftEntryChoice choice;
  final DraftEntryChoice? skills;
  @override
  State<DraftEntryForm> createState() => _DraftEntryFormState();
}

class _DraftEntryFormState extends State<DraftEntryForm> {
  final form = GlobalKey<FormState>();
  final values = <String, String>{};
  bool current = false, leaving = false;
  List<String>? selection;
  bool get changed => detailsChanged || selection != null;
  Future<void> pickSkills() async {
    final choice = widget.skills!;
    final selected = await chooseEntrySkills(
      context,
      choice,
      embedded: true,
      initial: selection,
      sent: widget.sent,
    );
    if (!mounted || selected == null) return;
    final original = choice.fields!['selected'] as List;
    final same =
        selected.length == original.length &&
        selected.asMap().entries.every((e) => e.value == original[e.key]);
    setState(() => selection = same ? null : selected);
  }

  bool get editing => widget.choice.fields != null;
  String get section => editing ? widget.choice.mode : widget.choice.key;
  bool get span =>
      section != 'certifications' &&
      section != 'publications' &&
      section != 'custom-line';
  @override
  void initState() {
    super.initState();
    current = widget.choice.fields?['current'] == true;
  }

  bool get detailsChanged => !editing
      ? values.isNotEmpty || current
      : current != (widget.choice.fields!['current'] == true) ||
            values.entries.any((e) {
              final old = widget.choice.fields![e.key];
              if (old is int) return int.tryParse(e.value) != old;
              return e.value != (old ?? '');
            });
  List<String> get requiredNames => switch (section) {
    'experience' || 'volunteering' => ['role', 'company'],
    'education' => ['degree', 'school'],
    'publications' => ['citation'],
    _ => ['name'],
  };
  Widget field(
    String key,
    String label,
    int limit, {
    bool long = false,
    bool date = false,
  }) => Padding(
    padding: const EdgeInsets.only(bottom: 12),
    child: TextFormField(
      key: ValueKey('draft-$key'),
      initialValue: widget.choice.fields?[key]?.toString() ?? '',
      decoration: InputDecoration(labelText: label),
      keyboardType: date
          ? TextInputType.number
          : long
          ? TextInputType.multiline
          : TextInputType.text,
      minLines: long ? 3 : 1,
      maxLines: long ? null : 1,
      onChanged: (v) => setState(() => values[key] = v),
      validator: (v) {
        final text = v ?? '';
        if (date) {
          if (text.isEmpty) return null;
          final n = int.tryParse(text);
          if (n == null ||
              !RegExp(r'^\d+$').hasMatch(text) ||
              n < (limit == 12 ? 1 : 1900) ||
              n > limit) {
            return limit == 12 ? 'Use 1–12' : 'Use 1900–2100';
          }
        } else if (text.length > limit) {
          return 'Maximum $limit characters';
        }
        if (!editing &&
            key == requiredNames.first &&
            requiredNames.every((k) => (values[k] ?? '').trim().isEmpty)) {
          return 'Enter ${requiredNames.join(' or ')}.';
        }
        return null;
      },
      onSaved: (v) => values[key] = v ?? '',
    ),
  );

  Widget dates(String year, String month, String label) => Row(
    children: [
      Expanded(child: field(year, '$label year', 2100, date: true)),
      const SizedBox(width: 12),
      Expanded(child: field(month, '$label month', 12, date: true)),
    ],
  );

  Future<void> leave(bool save) async {
    if (leaving) return;
    if (save && !form.currentState!.validate()) return;
    final ok = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        scrollable: true,
        title: Text(
          save
              ? editing
                    ? 'Save entry details?'
                    : 'Add to ${widget.choice.name}?'
              : 'Discard changes?',
        ),
        content: Text(
          save && widget.sent && !editing
              ? 'Add this entry to the saved copy only? Hidden sections stay hidden. The shared profile stays unchanged and nothing will be resent.'
              : save && widget.sent && selection != null
              ? 'Save the entry details and skill selection together on this copy? Your shared profile stays unchanged. Nothing will be resent.'
              : save && widget.sent
              ? 'Save these details on the sent copy? The résumé wording, delivery settings and shared profile stay unchanged. Nothing will be resent.'
              : save && selection != null
              ? detailsChanged
                    ? 'Save these details and the skill selection together? This application will keep its own profile copy and layout. The shared profile and résumé wording stay unchanged.'
                    : 'Save the skill selection to this résumé’s layout? The profile and résumé wording stay unchanged.'
              : save && editing
              ? 'This application will keep its own profile copy. The résumé wording and shared profile stay unchanged. Later profile changes require a manual refresh.'
              : save
              ? 'This will show the whole section on this résumé. The application will use its own profile copy. Later profile changes won’t apply automatically. Your shared profile stays unchanged.'
              : 'Your unsaved entry will be lost.',
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(ctx, false),
            child: const Text('Keep editing'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(ctx, true),
            child: Text(
              save
                  ? editing
                        ? 'Save details'
                        : 'Add entry'
                  : 'Discard',
            ),
          ),
        ],
      ),
    );
    if (!mounted || ok != true) return;
    form.currentState!.save();
    final result = <String, dynamic>{
      for (final e in values.entries)
        e.key:
            e.key.toLowerCase().endsWith('year') ||
                e.key.toLowerCase().endsWith('month')
            ? int.tryParse(e.value)
            : e.value,
      if (span) 'current': current,
      'skills': ?selection,
    };
    setState(() => leaving = true);
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (mounted) Navigator.pop(context, save ? result : null);
    });
  }

  @override
  Widget build(BuildContext context) => PopScope<Json>(
    canPop: leaving || !changed,
    onPopInvokedWithResult: (didPop, _) {
      if (!didPop) leave(false);
    },
    child: Scaffold(
      appBar: AppBar(title: Text(widget.choice.name)),
      body: SafeArea(
        child: SingleChildScrollView(
          padding: const EdgeInsets.all(16),
          child: Form(
            key: form,
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                if (section == 'experience' || section == 'volunteering') ...[
                  field('role', 'Role', 200),
                  field('company', 'Company or organization', 200),
                  field('descriptor', 'Description', 300),
                ] else if (section == 'projects') ...[
                  field('name', 'Project name', 200),
                  field('link', 'Link', 500),
                ] else if (section == 'education') ...[
                  field('degree', 'Degree', 200),
                  field('school', 'School', 200),
                ] else if (section == 'certifications') ...[
                  if (!editing) field('name', 'Certification name', 10000),
                  field('issuer', 'Issuer', 200),
                  field('credentialId', 'Credential ID', 200),
                  field('link', 'Link', 500),
                  dates('year', 'month', 'Issue'),
                  dates('expiryYear', 'expiryMonth', 'Expiry'),
                ] else if (section == 'custom-entry') ...[
                  field('title', 'Title', 3000),
                  field('subtitle', 'Subtitle', 300),
                  field('link', 'Link', 500),
                ] else ...[
                  if (!editing)
                    field('citation', 'Citation', 10000, long: true),
                  field('link', 'Link', 500),
                ],
                if (span) ...[
                  dates('startYear', 'startMonth', 'Start'),
                  dates('endYear', 'endMonth', 'End'),
                  SwitchListTile(
                    contentPadding: EdgeInsets.zero,
                    title: const Text('Current'),
                    value: current,
                    onChanged: (v) => setState(() => current = v),
                  ),
                  if (!editing && section == 'education')
                    field('notes', 'Notes', 10000, long: true)
                  else if (!editing)
                    field('bullets', 'Bullets', 10000, long: true),
                ],
                if (widget.skills != null) ...[
                  OutlinedButton(
                    onPressed: pickSkills,
                    child: const Text('Edit linked skills'),
                  ),
                  if (selection != null)
                    Text(
                      selection!.isEmpty
                          ? 'Skill line hidden on this entry'
                          : 'Selected skills: ${selection!.length}',
                    ),
                  const SizedBox(height: 12),
                ],
                FilledButton(
                  onPressed: editing && !changed ? null : () => leave(true),
                  child: Text(editing ? 'Review details' : 'Review entry'),
                ),
              ],
            ),
          ),
        ),
      ),
    ),
  );
}
