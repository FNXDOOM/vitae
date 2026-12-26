import 'package:flutter/material.dart';

import '../data/live_api.dart';
import 'asked_skill_dialog.dart';

typedef _Request = ({Json body, String key});

class AskedSkillsScreen extends StatefulWidget {
  const AskedSkillsScreen({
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
  State<AskedSkillsScreen> createState() => _AskedSkillsState();
}

class _AskedSkillsState extends State<AskedSkillsScreen> {
  AskedSkills? data;
  _Request? pending;
  Json? undo;
  String? error, notice, unsavedEvidence;
  bool busy = false;

  bool get ready =>
      widget.writable &&
      data != null &&
      !busy &&
      pending == null &&
      error == null;

  @override
  void initState() {
    super.initState();
    _load();
  }

  Future<void> _load() async {
    if (busy) return;
    setState(() {
      busy = true;
      error = null;
    });
    try {
      final fresh = await widget.api.askedSkills(widget.device, widget.profile);
      if (!mounted) return;
      setState(() {
        data = fresh;
        busy = false;
        pending = null;
        // Never rebase an existing Undo onto another device's later change.
        if (undo != null) {
          if (undo!['revision'] == null) {
            undo!['revision'] = fresh.revision;
          } else if (undo!['revision'] != fresh.revision) {
            undo = null;
            notice = null;
          }
        }
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        busy = false;
        error = e is LiveError
            ? e.message
            : 'Could not load requested skills. Reload to try again.';
      });
    }
  }

  Future<void> _send(Json change, {_Request? retry}) async {
    if (!widget.writable ||
        busy ||
        (retry == null ? !ready : !identical(retry.body, pending?.body))) {
      return;
    }
    final request =
        retry ??
        (body: {'revision': data!.revision, ...change}, key: draftKey());
    setState(() {
      busy = true;
      error = null;
      notice = null;
      undo = null;
    });
    try {
      await widget.api.changeAskedSkill(
        widget.device,
        widget.profile,
        request.body,
        request.key,
      );
    } catch (e) {
      if (!mounted) return;
      setState(() {
        busy = false;
        if (e is LiveError && e.status >= 400 && e.status < 500) {
          pending = null;
          error = e.message;
          final did = request.body['did'];
          if ((e.status == 409 || e.status == 400) &&
              did is String &&
              did.isNotEmpty) {
            unsavedEvidence = did;
          }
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
      pending = null;
      final body = request.body;
      if (body['did'] == unsavedEvidence) unsavedEvidence = null;
      if (body['on'] == true) {
        notice = body['action'] == 'HIDE'
            ? 'Skill hidden for this profile.'
            : 'Question hidden for this role.';
        undo = {...body, 'on': false}..remove('revision');
      } else {
        notice = body['action'] == 'ADD'
            ? 'Skill added to your profile.'
            : 'Dismissal undone.';
      }
    });
    await _load();
  }

  Future<void> _add(AskedSkill skill, {String? roleId}) async {
    final current = data;
    if (!ready || current == null) return;
    final answer = await showDialog<AskedSkillAnswer>(
      context: context,
      builder: (_) => AskedSkillDialog(
        skill: skill.name,
        initialRoleId: roleId,
        roles: {for (final r in current.roles) r.id: r.label},
      ),
    );
    if (!mounted ||
        !ready ||
        answer == null ||
        current.revision != data?.revision) {
      return;
    }
    await _send({
      'action': 'ADD',
      'key': skill.key,
      if (answer.roleId != null) ...{
        'roleId': answer.roleId,
        'did': answer.did,
      },
    });
  }

  bool _canAdd(AskedSkill skill) =>
      skill.name.length <= 100 &&
      !skill.name.contains(RegExp(r'[\r\n]')) &&
      skill.key.length <= 200;

  Widget _question(AskedSkills view, AskedRole role) {
    final skill = view.items.firstWhere((s) => s.key == role.promptKey);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Text(
          'Did you use ${skill.name} in this role?',
          style: Theme.of(context).textTheme.titleMedium,
        ),
        Text(role.label),
        Wrap(
          spacing: 8,
          children: [
            if (_canAdd(skill))
              TextButton(
                onPressed: ready ? () => _add(skill, roleId: role.id) : null,
                child: const Text('Add to role'),
              ),
            TextButton(
              onPressed: ready
                  ? () => _send({
                      'action': 'NOT_HERE',
                      'key': skill.key,
                      'roleId': role.id,
                      'on': true,
                    })
                  : null,
              child: const Text('Not here'),
            ),
          ],
        ),
        const Divider(),
      ],
    );
  }

  Widget _skill(AskedSkill skill, int postings) {
    return Padding(
      padding: const EdgeInsets.symmetric(vertical: 8),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(skill.name, style: Theme.of(context).textTheme.titleMedium),
          Text(
            '${skill.count} of $postings postings${skill.covered ? ' · Covered' : ''}',
          ),
          if (skill.companies.isNotEmpty) Text(skill.companies.join(', ')),
          if (widget.writable && !skill.covered)
            Wrap(
              spacing: 8,
              children: [
                if (_canAdd(skill))
                  TextButton(
                    onPressed: ready ? () => _add(skill) : null,
                    child: const Text('Add'),
                  ),
                if (skill.key.length <= 200)
                  TextButton(
                    onPressed: ready
                        ? () => _send({
                            'action': 'HIDE',
                            'key': skill.key,
                            'on': true,
                          })
                        : null,
                    child: const Text("I don't have this"),
                  ),
              ],
            ),
        ],
      ),
    );
  }

  @override
  Widget build(BuildContext context) => Scaffold(
    appBar: AppBar(
      title: const Text('What employers ask for'),
      actions: [
        IconButton(
          tooltip: 'Reload',
          onPressed: busy ? null : _load,
          icon: const Icon(Icons.refresh),
        ),
      ],
    ),
    body: SafeArea(
      child: ListView(
        key: ValueKey((notice, error)),
        padding: const EdgeInsets.all(16),
        children: [
          if (busy) const LinearProgressIndicator(),
          if (notice != null) Text(notice!),
          if (unsavedEvidence case final text?) ...[
            const Text(
              'This line was not saved. Copy it before leaving this screen.',
            ),
            SelectableText(text),
            Align(
              alignment: Alignment.centerLeft,
              child: TextButton(
                onPressed: () => setState(() => unsavedEvidence = null),
                child: const Text('Discard line'),
              ),
            ),
          ],
          if (undo != null && ready)
            Align(
              alignment: Alignment.centerLeft,
              child: TextButton(
                onPressed: () => _send(undo!),
                child: const Text('Undo'),
              ),
            ),
          if (error != null) ...[
            Text(error!),
            Wrap(
              children: [
                if (pending case final request?)
                  TextButton(
                    onPressed: busy
                        ? null
                        : () => _send(request.body, retry: request),
                    child: const Text('Retry change'),
                  ),
                TextButton(
                  onPressed: busy ? null : _load,
                  child: const Text('Reload skills'),
                ),
              ],
            ),
          ],
          if (data case final view?) ...[
            if (view.postings < 5)
              Text(
                'Suggestions appear after 5 postings ask for skills. So far, ${view.postings} in the last 90 days.',
              )
            else ...[
              Text('${view.postings} postings in the last 90 days'),
              const SizedBox(height: 16),
              if (widget.writable &&
                  view.roles.isNotEmpty &&
                  view.roles.first.promptKey.isNotEmpty &&
                  view.roles.first.promptKey.length <= 200)
                _question(view, view.roles.first),
              if (view.items.isEmpty)
                const Text('No requested skills to show.'),
              for (final skill in view.items) _skill(skill, view.postings),
            ],
          ],
        ],
      ),
    ),
  );
}
