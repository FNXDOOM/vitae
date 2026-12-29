import 'package:flutter/material.dart';

import '../data/demo_data.dart';
import '../data/live_api.dart';
import '../design/widgets.dart';

class DocumentHistory extends StatefulWidget {
  const DocumentHistory({
    super.key,
    required this.documents,
    required this.current,
    required this.versions,
    required this.restore,
  });

  final List<DocumentSummary> documents;
  final bool Function() current;
  final Future<List<VersionSummary>> Function(DocumentKind) versions;
  final Future<void> Function(String, List<Json>) restore;

  @override
  State<DocumentHistory> createState() => _DocumentHistoryState();
}

class _Version {
  _Version(this.document, this.history, this.index);
  final DocumentSummary document;
  final List<VersionSummary> history;
  final int index;
  VersionSummary get version => history[index];
  bool get hasPrevious => index + 1 < history.length;
  _Version get previous => _Version(document, history, index + 1);
  String get label {
    final name = switch (document.kind) {
      DocumentKind.resume => 'Resume',
      DocumentKind.coverLetter => 'Cover letter',
      DocumentKind.email => 'Email',
    };
    return '$name v${history.length - index}';
  }

  Json get target => {
    'kind': document.kind.wireName,
    'documentId': document.id,
    'expectedDocumentRevision': document.revision,
    'expectedLatestVersionId': history.first.id,
    'versionId': version.id,
  };
}

// Legacy saves group adjacent changes with matching descriptions within
// three seconds. A grouped restore has one exact save time but can restore
// versions from different dates, which appear in the individual details.
List<List<_Version>> _group(List<_Version> entries) {
  entries.sort((a, b) {
    final order = a.version.createdAt.compareTo(b.version.createdAt);
    return order != 0
        ? order
        : a.document.kind.index.compareTo(b.document.kind.index);
  });
  final groups = <List<_Version>>[];
  for (final item in entries) {
    final last = groups.lastOrNull;
    final first = last?.first.version;
    final version = item.version;
    if (last != null &&
        first != null &&
        first.cause == version.cause &&
        (first.detail == version.detail ||
            first.cause == VersionCause.restored &&
                version.createdAt == first.createdAt) &&
        version.createdAt.difference(first.createdAt) <=
            const Duration(seconds: 3) &&
        !last.any((it) => it.document.kind == item.document.kind)) {
      last.add(item);
    } else {
      groups.add([item]);
    }
  }
  return groups.reversed.toList();
}

class _DocumentHistoryState extends State<DocumentHistory> {
  late Future<List<List<_Version>>> history = load();
  bool saving = false;
  String? error;
  Future<void> Function()? retry;

  Future<List<List<_Version>>> load() async {
    final entries = <_Version>[];
    for (final doc in widget.documents) {
      if (!widget.current()) throw const LiveError('Application changed.');
      final list = await widget.versions(doc.kind);
      if (list.length != doc.versionCount ||
          list.map((v) => v.id).toSet().length != list.length) {
        throw const LiveError('History changed.');
      }
      for (var i = 0; i < list.length; i++) {
        if (i > 0 && !list[i].createdAt.isBefore(list[i - 1].createdAt)) {
          throw const LiveError('Ambiguous version order.');
        }
        entries.add(_Version(doc, list, i));
      }
    }
    return _group(entries);
  }

  Future<void> confirm(List<_Version> selection) async {
    if (!widget.current() || saving || error != null) return;
    final ok = await showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        title: const Text('Restore these versions?'),
        scrollable: true,
        content: Text(
          '${selection.map((v) => v.label).join('\n')}\n\nThis restores saved text and associated settings. Each changed document gets a new version. Nothing will be sent.',
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(context, false),
            child: const Text('Cancel'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(context, true),
            child: const Text('Confirm restore'),
          ),
        ],
      ),
    );
    if (ok != true || !mounted || saving || !widget.current()) return;
    final key = draftKey();
    final targets = selection.map((v) => v.target).toList(growable: false);
    await submit(() => widget.restore(key, targets));
  }

  Future<void> submit(Future<void> Function() send) async {
    if (saving || !widget.current()) return;
    setState(() => saving = true);
    try {
      await send();
      if (!mounted) return;
      if (widget.current()) {
        Navigator.pop(context);
      } else {
        setState(() => saving = false);
      }
    } catch (e) {
      if (!mounted) return;
      final status = e is LiveError ? e.status : 0;
      final rejected = const {
        400,
        401,
        403,
        404,
        409,
        413,
        415,
        422,
      }.contains(status);
      setState(() {
        saving = false;
        retry = rejected ? null : send;
        error = rejected
            ? 'These versions may already be current or unavailable. Go back and refresh the application.'
            : 'Restore unconfirmed. Retry this request or go back to check the saved documents.';
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    return PopScope<void>(
      canPop: !saving,
      child: Scaffold(
        appBar: AppBar(title: const Text('Document history')),
        body: SafeArea(
          child: FutureBuilder<List<List<_Version>>>(
            future: history,
            builder: (context, snapshot) {
              if (!widget.current() || snapshot.hasError) {
                return const Padding(
                  padding: EdgeInsets.all(20),
                  child: Text(
                    'Could not verify the document history. Go back and refresh the application.',
                  ),
                );
              }
              if (saving || !snapshot.hasData) {
                return const Center(child: CircularProgressIndicator());
              }
              if (error != null) {
                return ListView(
                  padding: const EdgeInsets.all(20),
                  children: [
                    Text(error!),
                    if (retry != null)
                      TextButton(
                        onPressed: () => submit(retry!),
                        child: const Text('Retry restore'),
                      ),
                  ],
                );
              }
              final groups = snapshot.requireData;
              return ListView.separated(
                padding: const EdgeInsets.all(16),
                itemCount: groups.length,
                separatorBuilder: (_, _) => const SizedBox(height: 12),
                itemBuilder: (context, index) {
                  final group = groups[index];
                  final first = group.first.version;
                  final date = first.createdAt;
                  final action = switch (first.cause) {
                    VersionCause.written => 'Written',
                    VersionCause.byHand => 'Edited by hand',
                    VersionCause.beforeRestore => 'Before restore',
                    VersionCause.refined => 'Refined',
                    VersionCause.regenerated => 'Rewritten',
                    VersionCause.undone => 'Undone',
                    VersionCause.trimmed => 'Trimmed',
                    VersionCause.restored => 'Restored',
                  };
                  return PaperCard(
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Text(
                          '$action · ${formatLongDate(date)} · ${formatClock(date)}',
                          style: Theme.of(context).textTheme.bodySmall,
                        ),
                        const SizedBox(height: 6),
                        Text(
                          group.map((v) => v.label).join(' · '),
                          style: Theme.of(context).textTheme.titleMedium,
                        ),
                        if (first.detail.isNotEmpty &&
                            first.cause != VersionCause.restored)
                          Text(first.detail),
                        if (index == 0 && group.every((v) => v.hasPrevious))
                          TextButton(
                            onPressed: () =>
                                confirm(group.map((v) => v.previous).toList()),
                            child: const Text('Undo latest change'),
                          )
                        else if (index > 0)
                          TextButton(
                            onPressed: () => confirm(group),
                            child: const Text('Go back to this'),
                          ),
                      ],
                    ),
                  );
                },
              );
            },
          ),
        ),
      ),
    );
  }
}
