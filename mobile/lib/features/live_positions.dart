import 'package:flutter/material.dart';
import 'package:url_launcher/url_launcher.dart';

import '../data/demo_data.dart';
import '../data/position.dart';
import '../design/widgets.dart';

class LivePositions extends StatefulWidget {
  const LivePositions({
    super.key,
    required this.page,
    required this.busy,
    required this.saved,
    required this.canChange,
    required this.canUnsave,
    this.searchPortals,
    this.score,
    this.canStartScore = true,
    this.canStartSearch = true,
    this.webApplication = true,
    required this.load,
    required this.save,
    required this.unsave,
    required this.start,
    required this.items,
    required this.open,
  });
  final PositionPage page;
  final bool busy, saved, canChange, canUnsave;
  final bool canStartScore, canStartSearch, webApplication;
  final VoidCallback? searchPortals;
  final void Function(Position, bool)? score;
  final void Function(bool saved, String? after) load;
  final ValueChanged<Position> save, unsave, start;
  final List<ApplicationItem> items;
  final ValueChanged<ApplicationItem> open;
  @override
  State<LivePositions> createState() => _LivePositionsState();
}

class _LivePositionsState extends State<LivePositions> {
  final skipped = <String>[];
  String filter = '';
  final search = TextEditingController();

  @override
  void dispose() {
    search.dispose();
    super.dispose();
  }

  Future<void> _source(Uri uri) async {
    try {
      if (await launchUrl(uri, mode: LaunchMode.externalApplication)) return;
    } catch (_) {}
    if (mounted) {
      ScaffoldMessenger.of(context).showSnackBar(
        const SnackBar(content: Text('Could not open the posting.')),
      );
    }
  }

  @override
  Widget build(BuildContext context) {
    final jobs = widget.page.items.where(
      (j) =>
          !skipped.contains(j.id) &&
          [
            j.title,
            j.company,
            j.location,
            j.source,
            j.remote == true ? 'remote' : '',
          ].any((s) => s.toLowerCase().contains(filter)),
    );
    final job = jobs.firstOrNull;
    final existing = job == null || job.url.isEmpty
        ? null
        : widget.items.where((item) => item.postingUrl == job.url).firstOrNull;
    final url = Uri.tryParse(job?.url ?? '');
    void skip() {
      if (!widget.busy && job != null && !skipped.contains(job.id)) {
        setState(() => skipped.add(job.id));
      }
    }

    void save() {
      if (!widget.busy && job != null && widget.canChange && !widget.saved) {
        widget.save(job);
      }
    }

    void unsave() {
      if (!widget.busy &&
          job != null &&
          widget.saved &&
          widget.canChange &&
          widget.canUnsave) {
        widget.unsave(job);
      }
    }

    return ListView(
      padding: const EdgeInsets.fromLTRB(20, 10, 20, 28),
      children: [
        const SectionHeading(
          'Match Deck',
          subtitle:
              'From your shared Vitae library. Scores use the selected profile.',
        ),
        Wrap(
          spacing: 8,
          children: [
            for (final saved in [false, true])
              ChoiceChip(
                label: Text(saved ? 'Saved' : 'Positions'),
                selected: widget.saved == saved,
                onSelected: widget.busy
                    ? null
                    : (_) {
                        if (saved == widget.saved) return;
                        search.clear();
                        setState(() {
                          filter = '';
                          skipped.clear();
                        });
                        widget.load(saved, null);
                      },
              ),
            if (widget.searchPortals != null)
              TextButton.icon(
                onPressed: widget.busy ? null : widget.searchPortals,
                icon: Icon(
                  widget.canStartSearch ? Icons.travel_explore : Icons.history,
                ),
                label: Text(
                  widget.canStartSearch
                      ? 'Search portals'
                      : 'Check last search',
                ),
              ),
          ],
        ),
        TextField(
          controller: search,
          decoration: const InputDecoration(
            labelText: 'Filter this page',
            hintText: 'Role, place, remote or source',
            prefixIcon: Icon(Icons.search),
          ),
          onChanged: (v) => setState(() => filter = v.toLowerCase().trim()),
        ),
        const SizedBox(height: 16),
        if (job == null)
          EmptyState(
            title: filter.isNotEmpty
                ? 'No matches on this page'
                : widget.saved
                ? 'No more saved positions'
                : 'End of this deck',
            message: widget.page.next != null
                ? 'Load the next page to keep looking.'
                : widget.searchPortals != null && widget.canStartSearch
                ? 'Search portals to add positions.'
                : widget.webApplication
                ? 'Run a search in the web app to add positions.'
                : 'Try a different filter or refresh the shared library.',
            icon: Icons.work_outline,
          )
        else
          GestureDetector(
            key: ValueKey(job.id),
            onHorizontalDragEnd: (details) {
              final speed = details.primaryVelocity ?? 0;
              if (speed < -600) skip();
              if (speed > 600) save();
            },
            child: PaperCard(
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Text(
                    [
                      job.source,
                      if (job.postedAt != null) formatShortDate(job.postedAt!),
                    ].join(' · '),
                  ),
                  const SizedBox(height: 10),
                  Text(
                    job.title,
                    style: Theme.of(context).textTheme.headlineMedium,
                  ),
                  Text(
                    job.company,
                    style: Theme.of(context).textTheme.titleMedium,
                  ),
                  Text(
                    [
                      job.location,
                      if (job.remote == true) 'Remote',
                      job.salary,
                    ].where((s) => s.isNotEmpty).join(' · '),
                  ),
                  const SizedBox(height: 12),
                  Text(
                    job.score == null
                        ? 'Not scored for this profile'
                        : '${job.score}% match',
                  ),
                  const SizedBox(height: 12),
                  Wrap(
                    spacing: 8,
                    children: [
                      OutlinedButton(
                        onPressed: widget.busy ? null : skip,
                        child: const Text('Skip for now'),
                      ),
                      if (widget.score != null && job.complete) ...[
                        if (widget.canStartScore)
                          TextButton(
                            onPressed: widget.busy
                                ? null
                                : () => widget.score!(job, true),
                            child: const Text('Score position'),
                          ),
                        TextButton(
                          onPressed: widget.busy
                              ? null
                              : () => widget.score!(job, false),
                          child: const Text('Check score status'),
                        ),
                      ],
                      if (!widget.saved && widget.canChange)
                        FilledButton(
                          onPressed: widget.busy ? null : save,
                          child: const Text('Save'),
                        ),
                      if (widget.saved && widget.canChange && widget.canUnsave)
                        FilledButton(
                          onPressed: widget.busy ? null : unsave,
                          child: const Text('Unsave'),
                        ),
                      if (existing != null)
                        TextButton(
                          onPressed: widget.busy
                              ? null
                              : () => widget.open(existing),
                          child: const Text('Open application'),
                        )
                      else if (widget.canChange)
                        TextButton(
                          onPressed: widget.busy
                              ? null
                              : () => widget.start(job),
                          child: const Text('Start application'),
                        ),
                    ],
                  ),
                  if (url != null &&
                      ['http', 'https'].contains(url.scheme) &&
                      url.host.isNotEmpty &&
                      url.userInfo.isEmpty)
                    TextButton.icon(
                      onPressed: () => _source(url),
                      icon: const Icon(Icons.open_in_new),
                      label: Text('Open ${url.host}'),
                    ),
                  if (job.description.isNotEmpty)
                    Material(
                      color: Colors.transparent,
                      child: ExpansionTile(
                        key: ValueKey(job.id),
                        title: Text(
                          job.complete ? 'Full posting' : 'Posting excerpt',
                        ),
                        children: [SelectableText(job.description)],
                      ),
                    ),
                ],
              ),
            ),
          ),
        if (skipped.isNotEmpty)
          TextButton(
            onPressed: widget.busy
                ? null
                : () => setState(() => skipped.removeLast()),
            child: const Text('Undo skip'),
          ),
        if (widget.page.next != null)
          TextButton(
            onPressed: widget.busy
                ? null
                : () => widget.load(widget.saved, widget.page.next),
            child: const Text('Next page'),
          ),
      ],
    );
  }
}
