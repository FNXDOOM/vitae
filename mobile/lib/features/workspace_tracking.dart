import 'package:flutter/material.dart';

import '../data/live_api.dart';
import '../design/tokens.dart';

class WorkspaceTracking extends StatefulWidget {
  const WorkspaceTracking({
    super.key,
    required this.api,
    required this.device,
    required this.profile,
    required this.capabilities,
    required this.subject,
  });
  final LiveApi api;
  final Device device;
  final String profile, subject;
  final Json capabilities;
  @override
  State<WorkspaceTracking> createState() => _TrackingState();
}

class _TrackingState extends State<WorkspaceTracking> {
  final values = <String, String>{};
  DossierStage stage = DossierStage.draft;
  ({String area, String revision, String id, String label})? link;
  ({Json body, String key})? pending;
  bool busy = false;
  String? error;
  bool get locked => busy || pending != null;
  bool get allowed =>
      widget.capabilities['workspace.applications.change'] == true &&
      widget.capabilities['applications.create'] == true;

  Future<void> choose(String area) async {
    if (locked ||
        !allowed ||
        widget.capabilities['workspace.$area.change'] != true) {
      return;
    }
    setState(() {
      busy = true;
      error = null;
    });
    try {
      final data = await widget.api.readWorkspace(
        widget.device,
        widget.profile,
        area,
      );
      final entries = (data['items'] as List)
          .cast<Json>()
          .where((v) => v['linkable'] == true)
          .toList();
      if (!mounted) return;
      if (entries.isEmpty) {
        setState(() => error = 'No unlinked $area are available.');
        return;
      }
      String label(Json item) => [
        item['company'],
        item['title'],
        item['place'],
      ].whereType<String>().where((s) => s.isNotEmpty).join(' · ');
      setState(() => busy = false);
      final picked = await showDialog<Json>(
        context: context,
        builder: (c) => Dialog(
          child: ListView.builder(
            shrinkWrap: true,
            itemCount: entries.length,
            itemBuilder: (_, i) => ListTile(
              title: Text(label(entries[i])),
              subtitle: Text(
                entries[i]['source'] as String? ??
                    entries[i]['status'] as String,
              ),
              onTap: () => Navigator.pop(c, entries[i]),
            ),
          ),
        ),
      );
      if (mounted && picked != null) {
        setState(
          () => link = (
            area: area,
            revision: data['revision'] as String,
            id: picked['id'] as String,
            label: label(picked),
          ),
        );
      }
    } catch (e) {
      if (mounted) {
        setState(
          () => error = e is LiveError ? e.message : 'Could not load $area.',
        );
      }
    } finally {
      if (mounted) setState(() => busy = false);
    }
  }

  bool dateOK(String text, {bool sent = false}) {
    if (text.isEmpty) return !sent;
    final date = DateTime.tryParse(text);
    return date != null &&
        date.year > 0 &&
        date.toIso8601String().split('T').first == text &&
        (!sent || !date.isAfter(DateTime.now()));
  }

  Future<void> save() async {
    if (busy || !allowed) return;
    if (pending == null) {
      final sent = stage != DossierStage.draft;
      String? problem;
      if ((values['company'] ?? '').isEmpty && (values['role'] ?? '').isEmpty) {
        problem = 'Enter a company or role.';
      } else if (sent && !dateOK(values['sentOn'] ?? '', sent: true)) {
        problem = 'Enter the day you sent it, no later than today.';
      } else if (!dateOK(values['deadline'] ?? '')) {
        problem = 'Enter a valid deadline or leave it empty.';
      }
      if (problem != null) {
        setState(() => error = problem);
        return;
      }
      final body = <String, dynamic>{
        ...values,
        'status': stage.name.toUpperCase(),
      };
      if (!sent) body.remove('sentOn');
      if (link case final selected?) {
        body[selected.area == 'postings' ? 'postingId' : 'startupId'] =
            selected.id;
        body['linkRevision'] = selected.revision;
      }
      pending = (body: body, key: draftKey());
    }
    setState(() {
      busy = true;
      error = null;
    });
    try {
      await widget.api.trackApplication(
        widget.device,
        widget.profile,
        pending!.body,
        pending!.key,
      );
      if (mounted) Navigator.pop(context, true);
    } catch (e) {
      if (!mounted) return;
      setState(() {
        busy = false;
        if (e is LiveError &&
            e.status >= 400 &&
            e.status < 500 &&
            e.status != 408 &&
            e.status != 429) {
          pending = null;
          error = e.status == 409
              ? 'The selection changed. Choose it again or remove the link.'
              : e.message;
        } else {
          error =
              'Save unconfirmed. Retry the same request or check your applications before creating another.';
        }
      });
    }
  }

  Widget field(String key, String label, int max, {int lines = 1}) => TextField(
    key: ValueKey('track-$key'),
    readOnly: locked,
    maxLength: max,
    maxLines: lines,
    decoration: InputDecoration(labelText: label),
    onChanged: (v) => values[key] = v.trim(),
  );

  @override
  Widget build(BuildContext context) => PopScope<bool>(
    canPop: !busy,
    child: Scaffold(
      appBar: AppBar(title: const Text('Track an application')),
      body: SafeArea(
        child: SingleChildScrollView(
          padding: const EdgeInsets.all(16),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Text(
                widget.subject,
                style: Theme.of(context).textTheme.titleMedium,
              ),
              const Text(
                'Record the current stage. Nothing will be generated or sent.',
              ),
              field('company', 'Company', 200),
              field('role', 'Role', 200),
              if (widget.capabilities['applications.firstSend'] == true)
                DropdownButtonFormField<DossierStage>(
                  initialValue: stage,
                  decoration: const InputDecoration(labelText: 'Stage'),
                  items: [
                    for (final option in DossierStage.values)
                      DropdownMenuItem(
                        value: option,
                        child: Text(option.label),
                      ),
                  ],
                  onChanged: locked
                      ? null
                      : (s) => setState(() {
                          stage = s!;
                          if (stage == DossierStage.draft) {
                            values.remove('sentOn');
                          }
                        }),
                ),
              if (stage != DossierStage.draft) ...[
                const Text(
                  'This saves a first-send snapshot using your current profile.',
                ),
                field('sentOn', 'Sent on (YYYY-MM-DD)', 10),
              ],
              field('deadline', 'Deadline (YYYY-MM-DD)', 10),
              field('note', 'Private note', 5000, lines: 3),
              field('postingUrl', 'Posting URL', 2000),
              field('posting', 'Posting text', 100000, lines: 4),
              if (link case final selected?)
                ListTile(
                  title: Text(selected.label),
                  trailing: IconButton(
                    tooltip: 'Remove link',
                    icon: const Icon(Icons.close),
                    onPressed: locked
                        ? null
                        : () => setState(() => link = null),
                  ),
                ),
              Wrap(
                children: [
                  for (final area in ['postings', 'startups'])
                    if (widget.capabilities['workspace.$area.change'] == true)
                      TextButton(
                        onPressed: locked ? null : () => choose(area),
                        child: Text(
                          area == 'postings' ? 'Link posting' : 'Link startup',
                        ),
                      ),
                ],
              ),
              if (busy) const LinearProgressIndicator(),
              if (error != null)
                Text(
                  error!,
                  style: TextStyle(color: Theme.of(context).colorScheme.error),
                ),
              FilledButton(
                onPressed: busy || !allowed ? null : save,
                child: Text(
                  pending == null ? 'Save application' : 'Retry same request',
                ),
              ),
            ],
          ),
        ),
      ),
    ),
  );
}
