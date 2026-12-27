import 'package:flutter/material.dart';
import 'package:url_launcher/url_launcher.dart';
import '../data/live_api.dart';
import '../design/widgets.dart';

class AgentReview extends StatefulWidget {
  const AgentReview({
    super.key,
    required this.api,
    required this.device,
    required this.profile,
    required this.profileName,
    required this.writable,
    this.webReview = true,
    this.inspect = false,
    this.prepare = false,
  });
  final LiveApi api;
  final Device device;
  final String profile, profileName;
  final bool writable;
  final bool webReview;
  final bool inspect;
  final bool prepare;
  @override
  State<AgentReview> createState() => _AgentReviewState();
}

class _AgentReviewState extends State<AgentReview> {
  AgentPage? page;
  CandidatePage? candidates;
  bool browsing = false;
  bool busy = false;
  String? error;
  String? notice;
  ({AgentDraft draft, bool approve})? retry;

  @override
  void initState() {
    super.initState();
    load();
  }

  Future<void> load({String? after}) async {
    if (busy) return;
    setState(() {
      busy = true;
      retry = null;
      error = null;
      page = null;
      candidates = null;
    });
    try {
      if (browsing) {
        final result = await widget.api.candidates(
          widget.device,
          widget.profile,
          after,
        );
        if (mounted) {
          setState(() {
            candidates = result;
            busy = false;
          });
        }
        return;
      }
      final next = await widget.api.agentDrafts(
        widget.device,
        widget.profile,
        after,
      );
      if (mounted) {
        setState(() {
          page = next;
          busy = false;
        });
      }
    } catch (_) {
      if (mounted) {
        setState(() {
          busy = false;
          error = 'Could not load the queue. Refresh or reconnect to Vitae.';
        });
      }
    }
  }

  Future<void> inspect(AgentDraft draft) async {
    if (busy) return;
    setState(() => busy = true);
    try {
      final documents = await widget.api.agentDocuments(
        widget.device,
        widget.profile,
        draft,
      );
      if (!mounted) return;
      setState(() => busy = false);
      await showDialog<void>(
        context: context,
        builder: (ctx) => Scaffold(
          appBar: AppBar(
            title: Text(draft.title),
            leading: CloseButton(onPressed: () => Navigator.pop(ctx)),
          ),
          body: SafeArea(
            child: ListView(
              padding: const EdgeInsets.all(20),
              children: [
                Text('${draft.company} · ${widget.profileName}'),
                Text(
                  widget.webReview
                      ? 'Prepared text only. Check the final layout on the web.'
                      : 'Review the prepared text before adding this draft to Track.',
                ),
                for (final entry in documents.entries) ...[
                  const SizedBox(height: 24),
                  Text(switch (entry.key) {
                    'RESUME' => 'Resume',
                    'COVER_LETTER' => 'Cover letter',
                    _ => 'Email',
                  }, style: Theme.of(ctx).textTheme.headlineSmall),
                  for (final unit in entry.value) ...[
                    const SizedBox(height: 16),
                    Text(
                      unit.label,
                      style: Theme.of(ctx).textTheme.titleMedium,
                    ),
                    SelectableText(unit.text),
                    for (final claim in unit.unverified ?? const <String>[])
                      Text(
                        'Verify: $claim',
                        style: TextStyle(
                          color: Theme.of(ctx).colorScheme.error,
                        ),
                      ),
                  ],
                ],
              ],
            ),
          ),
        ),
      );
    } catch (_) {
      if (mounted) {
        setState(() {
          page = null;
          error = widget.webReview
              ? 'Could not verify these documents. Refresh the queue or review on the web.'
              : 'Could not verify these documents. Refresh the queue and try again.';
        });
      }
    } finally {
      if (mounted) setState(() => busy = false);
    }
  }

  Future<void> review(AgentDraft draft) async {
    final uri = widget.device.origin.replace(
      pathSegments: ['applications', draft.applicationId],
    );
    try {
      if (await launchUrl(uri, mode: LaunchMode.externalApplication)) return;
    } catch (_) {}
    if (mounted) {
      ScaffoldMessenger.of(context).showSnackBar(
        const SnackBar(content: Text('Could not open Vitae in the browser.')),
      );
    }
  }

  Future<void> decide(AgentDraft draft, bool approve) async {
    if (busy || !widget.writable) return;
    final confirmed = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        scrollable: true,
        title: Text(approve ? 'Add draft to Track?' : 'Delete this draft?'),
        content: Text(
          '${draft.title} · ${draft.company}\n${widget.profileName}\n\n${approve ? 'This adds a draft to your applications. Nothing will be sent.' : 'This permanently deletes the draft, its documents, chat and notes. The posting will be dismissed in the shared library. This cannot be undone.'}',
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(ctx, false),
            child: const Text('Cancel'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(ctx, true),
            style: approve
                ? null
                : FilledButton.styleFrom(
                    backgroundColor: Theme.of(ctx).colorScheme.error,
                  ),
            child: Text(approve ? 'Add to Track' : 'Delete draft'),
          ),
        ],
      ),
    );
    if (!mounted ||
        confirmed != true ||
        busy ||
        page?.items.contains(draft) != true) {
      return;
    }
    await submitDecision(draft, approve);
  }

  Future<void> submitDecision(AgentDraft draft, bool approve) async {
    if (busy || !widget.writable) return;
    setState(() {
      busy = true;
      notice = null;
      error = null;
      retry = null;
    });
    try {
      await widget.api.decideAgentDraft(
        widget.device,
        widget.profile,
        draft,
        approve,
      );
    } catch (e) {
      if (!mounted) return;
      setState(() {
        busy = false;
        page = null;
        if (e is LiveError && [400, 401, 403, 404, 409].contains(e.status)) {
          error =
              'Decision rejected. Refresh to check the draft and your access.';
        } else {
          retry = (draft: draft, approve: approve);
          error =
              '${draft.title} · ${draft.company}\n'
              '${approve ? "Approval" : "Dismissal"} unconfirmed. '
              'Retry the same decision or refresh to check the queue.';
        }
      });
      return;
    }
    if (!mounted) return;
    busy = false;
    notice = approve
        ? 'Added to Track as a draft. Nothing was sent.'
        : 'Draft deleted and posting dismissed.';
    await load();
  }

  Future<void> prepare(AgentCandidate item) async {
    if (busy || item.pending || !widget.prepare || !widget.writable) return;
    final approved = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: const Text('Prepare a draft?'),
        scrollable: true,
        content: Text(
          '${item.title} · ${item.company}\n\nDossier will share the posting and relevant details from ${widget.profileName} with your configured AI provider to write a resume and cover letter. This may incur charges. Nothing will be sent to the employer.',
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(ctx, false),
            child: const Text('Cancel'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(ctx, true),
            child: const Text('Prepare with AI'),
          ),
        ],
      ),
    );
    if (!mounted || approved != true || busy) return;
    setState(() {
      busy = true;
      candidates = null;
      error = null;
      notice = null;
    });
    try {
      await widget.api.prepareCandidate(widget.device, widget.profile, item);
      if (mounted) {
        setState(() {
          busy = false;
          notice =
              'Preparation requested. Refresh to check progress, then open Drafts to review.';
        });
      }
    } catch (_) {
      if (mounted) {
        setState(() {
          busy = false;
          error =
              'Preparation could not be confirmed. Refresh the queue and check Drafts before taking further action.';
        });
      }
    }
  }

  @override
  Widget build(BuildContext context) {
    final current = page;
    return Scaffold(
      appBar: AppBar(
        leading: IconButton(
          tooltip: 'Close agent drafts',
          icon: const Icon(Icons.close),
          onPressed: () => Navigator.pop(context),
        ),
        title: const Text('Agent drafts'),
        actions: [
          IconButton(
            tooltip: 'Refresh drafts',
            onPressed: busy ? null : () => load(),
            icon: const Icon(Icons.refresh),
          ),
        ],
      ),
      body: SafeArea(
        child: ListView(
          padding: const EdgeInsets.all(20),
          children: [
            Text(
              widget.profileName,
              style: Theme.of(context).textTheme.titleLarge,
            ),
            const SizedBox(height: 8),
            if (widget.prepare && widget.writable)
              Wrap(
                spacing: 8,
                children: [
                  for (final show in [false, true])
                    ChoiceChip(
                      label: Text(show ? 'Candidates' : 'Drafts'),
                      selected: browsing == show,
                      onSelected: busy
                          ? null
                          : (_) {
                              if (show == browsing) return;
                              browsing = show;
                              notice = null;
                              load();
                            },
                    ),
                ],
              ),
            if (browsing) ...[
              const Text(
                'Complete postings scored for this profile appear here.',
              ),
              if (candidates?.items.isEmpty == true)
                const Text('No eligible candidates'),
              for (final item in candidates?.items ?? const <AgentCandidate>[])
                Padding(
                  padding: const EdgeInsets.only(top: 16),
                  child: PaperCard(
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Text(
                          item.title,
                          style: Theme.of(context).textTheme.titleLarge,
                        ),
                        Text('${item.company} · ${item.score}/100'),
                        Text(
                          item.excerpt,
                          maxLines: 6,
                          overflow: TextOverflow.ellipsis,
                        ),
                        if (item.pending)
                          const Text(
                            'Preparation pending or unconfirmed. Check Drafts before taking further action.',
                          )
                        else
                          TextButton(
                            onPressed: busy ? null : () => prepare(item),
                            child: const Text('Prepare draft'),
                          ),
                      ],
                    ),
                  ),
                ),
              if (candidates?.next != null)
                TextButton(
                  onPressed: busy ? null : () => load(after: candidates!.next),
                  child: const Text('More candidates'),
                ),
            ] else
              const Text('Pending drafts stay off your board until approved.'),
            if (!widget.writable) const Text('Review only on this device.'),
            const SizedBox(height: 16),
            if (notice != null) Text(notice!),
            if (busy) const LinearProgressIndicator(),
            if (error != null)
              Text(
                error!,
                style: TextStyle(color: Theme.of(context).colorScheme.error),
              ),
            if (retry case final attempt?)
              TextButton(
                onPressed: busy || !widget.writable
                    ? null
                    : () => submitDecision(attempt.draft, attempt.approve),
                child: Text(
                  attempt.approve ? 'Retry approval' : 'Retry dismissal',
                ),
              ),
            if (current != null && current.items.isEmpty)
              const Text('No drafts awaiting review'),
            for (final draft in current?.items ?? const <AgentDraft>[])
              Padding(
                padding: const EdgeInsets.only(bottom: 16),
                child: PaperCard(
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Text(
                        draft.title,
                        style: Theme.of(context).textTheme.titleLarge,
                      ),
                      Text(
                        [
                          draft.company,
                          draft.place,
                          draft.source,
                        ].where((s) => s.isNotEmpty).join(' · '),
                      ),
                      const SizedBox(height: 12),
                      Text(
                        draft.excerpt,
                        maxLines: 6,
                        overflow: TextOverflow.ellipsis,
                      ),
                      const SizedBox(height: 12),
                      Text('${draft.documents} prepared documents'),
                      if (widget.inspect && draft.documents > 0)
                        TextButton.icon(
                          onPressed: busy ? null : () => inspect(draft),
                          icon: const Icon(Icons.description_outlined),
                          label: const Text('Read documents'),
                        ),
                      if (widget.webReview)
                        TextButton.icon(
                          onPressed: busy ? null : () => review(draft),
                          icon: const Icon(Icons.open_in_new),
                          label: const Text('Review on the web'),
                        ),
                      if (widget.writable)
                        Wrap(
                          spacing: 8,
                          children: [
                            FilledButton(
                              onPressed: busy
                                  ? null
                                  : () => decide(draft, true),
                              child: const Text('Approve'),
                            ),
                            TextButton(
                              onPressed: busy
                                  ? null
                                  : () => decide(draft, false),
                              child: const Text('Dismiss'),
                            ),
                          ],
                        ),
                    ],
                  ),
                ),
              ),
            if (current?.next != null)
              TextButton(
                onPressed: busy ? null : () => load(after: current!.next),
                child: const Text('Next page'),
              ),
          ],
        ),
      ),
    );
  }
}
