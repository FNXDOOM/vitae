import 'package:flutter/material.dart';
import '../data/live_api.dart';

String coverageLabel(List<SavedRequirement> items) {
  final hit = items.where((item) => item.result != 'gap').length;
  return '$hit of ${items.length} requirements covered';
}

class LiveMatch extends StatefulWidget {
  const LiveMatch({
    super.key,
    required this.items,
    required this.roles,
    this.moreRoles,
    required this.addSkill,
    required this.change,
    required this.refresh,
    required this.close,
    required this.loadError,
  });
  final List<SavedRequirement> items;
  final Map<String, String> roles;
  final Future<Map<String, String>> Function(String)? moreRoles;
  final Future<void> Function(int, String, String, String)? addSkill;
  final Future<void> Function(SavedRequirement, String)? change;
  final Future<void> Function() refresh;
  final ValueChanged<bool> close;
  final String? loadError;
  @override
  State<LiveMatch> createState() => _LiveMatchState();
}

class _LiveMatchState extends State<LiveMatch> {
  bool busy = false;
  String? error;
  ({SavedRequirement item, String key})? pending;

  Future<void> reload() async {
    setState(() {
      busy = true;
      pending = null;
      error = null;
    });
    await widget.refresh();
    if (mounted) setState(() => busy = false);
  }

  Future<void> add(int index) async {
    final action = widget.addSkill;
    if (action == null || busy) return;
    final refresh = await showDialog<bool>(
      context: context,
      barrierDismissible: false,
      builder: (context) => _SkillReview(
        skill: widget.items[index].addable!,
        roles: widget.roles,
        moreRoles: widget.moreRoles,
        save: (role, line, key) => action(index, role, line, key),
      ),
    );
    if (mounted && refresh == true) await reload();
  }

  Future<void> save(SavedRequirement item) async {
    final change = widget.change;
    if (change == null || busy || widget.loadError != null) return;
    final attempt = pending ?? (item: item, key: draftKey());
    setState(() {
      busy = true;
      error = null;
    });
    try {
      await change(attempt.item, attempt.key);
    } catch (e) {
      if (!mounted) return;
      final rejected =
          e is LiveError && [400, 401, 403, 404, 409].contains(e.status);
      setState(() {
        busy = false;
        pending = rejected ? null : attempt;
        error = rejected
            ? 'Change rejected. Reload the requirements and check your access.'
            : 'Save unconfirmed. Retry the same change or reload to check.';
      });
      return;
    }
    if (mounted) await reload();
  }

  @override
  Widget build(BuildContext context) {
    final message = widget.loadError ?? error;
    final items = widget.items;
    return Scaffold(
      appBar: AppBar(
        title: const Text('Requirements'),
        leading: IconButton(
          tooltip: 'Back to activity',
          onPressed: busy ? null : () => widget.close(message != null),
          icon: const Icon(Icons.arrow_back),
        ),
      ),
      body: SafeArea(
        child: Column(
          children: [
            if (busy) const LinearProgressIndicator(),
            if (message != null)
              Padding(
                padding: const EdgeInsets.symmetric(horizontal: 20),
                child: Column(
                  children: [
                    Text(
                      message,
                      style: TextStyle(
                        color: Theme.of(context).colorScheme.error,
                      ),
                    ),
                    Wrap(
                      children: [
                        if (pending != null)
                          TextButton(
                            onPressed: busy ? null : () => save(pending!.item),
                            child: const Text('Retry save'),
                          ),
                        TextButton(
                          onPressed: busy ? null : reload,
                          child: const Text('Reload'),
                        ),
                      ],
                    ),
                  ],
                ),
              ),
            Expanded(
              child: ListView.builder(
                padding: const EdgeInsets.all(20),
                itemCount: items.length + 1,
                itemBuilder: (context, index) {
                  if (index == 0) {
                    if (items.isEmpty) {
                      return const Text('No saved requirements available.');
                    }
                    return Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Text(
                          coverageLabel(items),
                          style: Theme.of(context).textTheme.titleLarge,
                        ),
                        const SizedBox(height: 8),
                        const Text('Coverage includes partial matches.'),
                        if (widget.change != null)
                          const Text(
                            'Mark a gap to stop being asked about it for this application. Your profile stays unchanged.',
                          ),
                      ],
                    );
                  }
                  final item = items[index - 1];
                  final known = item.knownGapId != null;
                  final label = switch (item.result) {
                    'covered' => 'Covered',
                    'partial' => 'Partly covered',
                    _ => known ? 'Known gap' : 'Gap',
                  };
                  return Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      const Divider(height: 28),
                      Text(
                        item.requirement,
                        style: Theme.of(context).textTheme.titleMedium,
                      ),
                      Text(
                        item.mustHave == true ? '$label · Must-have' : label,
                      ),
                      if (item.note case final note?) Text(note),
                      if (item.result == 'gap' &&
                          !known &&
                          widget.addSkill != null &&
                          item.addable != null)
                        TextButton(
                          onPressed: busy || message != null
                              ? null
                              : () => add(index - 1),
                          child: Text('Add ${item.addable} to profile'),
                        ),
                      if (item.result == 'gap' && widget.change != null)
                        TextButton(
                          onPressed: busy || message != null
                              ? null
                              : () => save(item),
                          child: Text(known ? 'Undo' : 'I don’t have this'),
                        ),
                    ],
                  );
                },
              ),
            ),
          ],
        ),
      ),
    );
  }
}

class _SkillReview extends StatefulWidget {
  const _SkillReview({
    required this.skill,
    required this.roles,
    required this.moreRoles,
    required this.save,
  });
  final String skill;
  final Future<Map<String, String>> Function(String)? moreRoles;
  final Map<String, String> roles;
  final Future<void> Function(String, String, String) save;
  @override
  State<_SkillReview> createState() => _SkillReviewState();
}

class _SkillReviewState extends State<_SkillReview> {
  late final choices = {...widget.roles};
  late bool hasMore = choices.length == 100 && widget.moreRoles != null;
  String? pageError;
  Future<void> loadMore() async {
    if (busy || !hasMore) return;
    setState(() {
      busy = true;
      pageError = null;
    });
    try {
      final next = await widget.moreRoles!(choices.keys.last);
      if (!mounted) return;
      if (next.length > 100 || next.keys.any(choices.containsKey)) {
        throw const FormatException('Invalid role page');
      }
      setState(() {
        choices.addAll(next);
        hasMore = next.length == 100;
      });
    } catch (_) {
      if (mounted) {
        setState(
          () =>
              pageError = 'Could not load roles. Reopen the match to refresh.',
        );
      }
    } finally {
      if (mounted) {
        setState(() => busy = false);
      }
    }
  }

  String role = '', line = '';
  final key = draftKey();
  bool busy = false, rejected = false;
  String? error;
  Future<void> confirm() async {
    if (busy || rejected) return;
    setState(() => busy = true);
    try {
      await widget.save(role, line.trim(), key);
      if (mounted) Navigator.pop(context, true);
    } catch (e) {
      if (!mounted) return;
      setState(() {
        busy = false;
        rejected =
            e is LiveError && [400, 401, 403, 404, 409].contains(e.status);
        error = rejected
            ? 'Change rejected. Copy your text before reloading.'
            : 'Save unconfirmed. Retry the same change or reload to check.';
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    final locked = busy || error != null;
    return PopScope(
      canPop: !busy,
      child: AlertDialog(
        scrollable: true,
        title: Text('Add ${widget.skill}?'),
        content: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            const Text(
              'This updates your profile for other applications too. Only add skills you have.',
            ),
            if (widget.roles.isNotEmpty)
              DropdownButtonFormField<String>(
                initialValue: role,
                isExpanded: true,
                decoration: const InputDecoration(
                  labelText: 'Where did you use it?',
                ),
                items: [
                  const DropdownMenuItem(value: '', child: Text('Skills only')),
                  for (final entry in choices.entries)
                    DropdownMenuItem(
                      value: entry.key,
                      child: Text(entry.value, overflow: TextOverflow.ellipsis),
                    ),
                ],
                onChanged: locked
                    ? null
                    : (value) => setState(() {
                        role = value ?? '';
                        line = '';
                      }),
              ),
            if (hasMore)
              TextButton(
                onPressed: locked ? null : loadMore,
                child: const Text('Load more roles'),
              ),
            if (pageError != null) Text(pageError!),
            if (role.isNotEmpty)
              TextFormField(
                key: ValueKey(role),
                readOnly: locked,
                maxLength: 500,
                decoration: const InputDecoration(
                  labelText: 'Add a point to this role (optional)',
                ),
                onChanged: (v) => line = v,
              ),
            Text(
              role.isEmpty
                  ? 'This counts as partial coverage.'
                  : 'Linking this role counts as full coverage.',
            ),
            if (error != null) Text(error!),
            if (busy) const LinearProgressIndicator(),
          ],
        ),
        actions: [
          TextButton(
            onPressed: busy
                ? null
                : () => Navigator.pop(context, error != null),
            child: Text(error == null ? 'Cancel' : 'Reload'),
          ),
          if (!rejected)
            FilledButton(
              onPressed: busy ? null : confirm,
              child: Text(error == null ? 'Add to profile' : 'Retry save'),
            ),
        ],
      ),
    );
  }
}
