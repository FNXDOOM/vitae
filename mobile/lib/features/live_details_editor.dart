import 'package:flutter/material.dart';
import '../data/demo_data.dart';
import '../data/live_api.dart';

class LiveDetailsEditor extends StatefulWidget {
  const LiveDetailsEditor({
    super.key,
    required this.item,
    required this.current,
    required this.save,
  });
  final ApplicationItem item;
  final bool current;
  final Future<void> Function(Map<String, String>, String) save;
  @override
  State<LiveDetailsEditor> createState() => _LiveDetailsEditorState();
}

class _LiveDetailsEditorState extends State<LiveDetailsEditor> {
  static const labels = {
    'company': 'Company',
    'role': 'Role',
    'location': 'Location',
    'mode': 'Work mode',
    'salary': 'Posted salary',
    'postingUrl': 'Posting link',
  };
  late final original = <String, String>{
    'company': widget.item.company,
    'role': widget.item.storedRole ?? widget.item.role,
    'location': widget.item.location,
    'mode': widget.item.mode,
    'salary': widget.item.salary,
    'postingUrl': widget.item.postingUrl,
    'deadline': widget.item.deadline?.toIso8601String().substring(0, 10) ?? '',
  };
  late final values = Map.of(original);
  bool busy = false, rejected = false;
  String? key, error;
  Map<String, String>? pending;
  bool get locked => !widget.current || rejected || pending != null;
  Map<String, String> get changes => {
    for (final field in values.entries)
      if (field.value != original[field.key]) field.key: field.value,
  };
  bool get missingName =>
      values['company']!.isEmpty &&
      values['role']!.isEmpty &&
      (changes.containsKey('company') || changes.containsKey('role'));
  bool get invalidLink {
    final link = changes['postingUrl'];
    if (link == null || link.isEmpty) return false;
    final uri = Uri.tryParse(link.contains('://') ? link : 'https://$link');
    return uri == null ||
        !['http', 'https'].contains(uri.scheme) ||
        uri.host.isEmpty ||
        uri.userInfo.isNotEmpty ||
        link.contains('\\');
  }

  Future<void> pickDay() async {
    final day = await showDatePicker(
      context: context,
      initialDate: DateTime.tryParse(values['deadline']!) ?? DateTime.now(),
      firstDate: DateTime(1),
      lastDate: DateTime(9999, 12, 31),
    );
    if (day != null && mounted && !locked) {
      setState(
        () => values['deadline'] = day.toIso8601String().substring(0, 10),
      );
    }
  }

  Future<void> submit() async {
    if (busy ||
        rejected ||
        !widget.current ||
        missingName ||
        invalidLink ||
        changes.isEmpty) {
      return;
    }
    setState(() {
      pending ??= Map.unmodifiable(changes);
      key ??= draftKey();
      busy = true;
      error = null;
    });
    try {
      await widget.save(pending!, key!);
    } catch (e) {
      if (!mounted) return;
      setState(() {
        busy = false;
        if (e is LiveError && e.status == 400) {
          error = 'Check the field lengths and posting link before saving.';
          pending = null;
          key = null;
        } else {
          rejected = e is LiveError && [401, 403, 404, 409].contains(e.status);
          error = rejected
              ? 'Edit rejected. Copy your changes before reloading.'
              : 'Save unconfirmed. Retry the same changes or reload to check.';
        }
      });
      return;
    }
    if (mounted) Navigator.pop(context, true);
  }

  @override
  Widget build(BuildContext context) {
    final sent = widget.item.sentAt != null;
    final notice = widget.current
        ? error
        : 'Application or access changed. Copy your edits before reloading.';
    return Scaffold(
      appBar: AppBar(
        automaticallyImplyLeading: false,
        title: const Text('Edit details'),
        leading: IconButton(
          tooltip: 'Close editor',
          icon: const Icon(Icons.close),
          onPressed: busy ? null : () => Navigator.pop(context, locked),
        ),
      ),
      body: SafeArea(
        child: SingleChildScrollView(
          padding: const EdgeInsets.all(20),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              if (sent)
                const Text(
                  'Company and location are locked to preserve the address on sent letters.',
                ),
              for (final field in labels.entries)
                Padding(
                  padding: const EdgeInsets.only(top: 12),
                  child: TextFormField(
                    key: ValueKey('details-${field.key}'),
                    initialValue: original[field.key],
                    readOnly:
                        locked ||
                        sent &&
                            (field.key == 'company' || field.key == 'location'),
                    maxLength: field.key == 'postingUrl' ? 2000 : 200,
                    keyboardType: field.key == 'postingUrl'
                        ? TextInputType.url
                        : TextInputType.text,
                    decoration: InputDecoration(
                      labelText: field.value,
                      errorText: field.key == 'role' && missingName
                          ? 'Give a company or role.'
                          : field.key == 'postingUrl' && invalidLink
                          ? 'Use an HTTP or HTTPS link without credentials.'
                          : null,
                    ),
                    onChanged: (value) =>
                        setState(() => values[field.key] = value.trim()),
                  ),
                ),
              ListTile(
                contentPadding: EdgeInsets.zero,
                title: const Text('Application deadline'),
                subtitle: Text(
                  values['deadline']!.isEmpty
                      ? 'No deadline'
                      : values['deadline']!,
                ),
                onTap: locked ? null : pickDay,
                trailing: values['deadline']!.isEmpty
                    ? const Icon(Icons.calendar_today_outlined)
                    : IconButton(
                        tooltip: 'Clear deadline',
                        icon: const Icon(Icons.clear),
                        onPressed: locked
                            ? null
                            : () => setState(() => values['deadline'] = ''),
                      ),
              ),
              if (notice != null)
                Text(
                  notice,
                  style: TextStyle(color: Theme.of(context).colorScheme.error),
                ),
              if (busy) const LinearProgressIndicator(),
              FilledButton(
                onPressed:
                    busy ||
                        rejected ||
                        !widget.current ||
                        missingName ||
                        invalidLink ||
                        changes.isEmpty
                    ? null
                    : submit,
                child: Text(
                  locked && !rejected && widget.current
                      ? 'Retry save'
                      : 'Save details',
                ),
              ),
              TextButton(
                onPressed: busy ? null : () => Navigator.pop(context, locked),
                child: Text(locked ? 'Discard and reload' : 'Cancel'),
              ),
            ],
          ),
        ),
      ),
    );
  }
}
