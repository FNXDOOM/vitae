import 'package:flutter/material.dart';

import '../data/live_api.dart';
import 'custom_forms.dart';
import 'draft_entry_form.dart';
import 'draft_header_form.dart';
import 'draft_sync.dart';

class ResumeSectionsScreen extends StatefulWidget {
  const ResumeSectionsScreen({
    super.key,
    required this.api,
    required this.device,
    required this.profile,
    required this.name,
    required this.writable,
    this.application,
    this.sent = false,
    this.allowSentLayout = false,
    this.sentLayout = false,
    this.addSection = false,
    this.createSection = false,
    this.addItem = false,
    this.entries = noDraftEntries,
    this.current,
    this.onWrite,
  });
  final LiveApi api;
  final Device device;
  final String profile, name;
  final bool writable;
  final bool sent;
  final bool allowSentLayout, sentLayout;
  final bool addSection;
  final bool createSection;
  final bool addItem;
  final DraftEntryAccess entries;
  final String? application;
  final bool Function()? current;
  final VoidCallback? onWrite;

  @override
  State<ResumeSectionsScreen> createState() => _ResumeSectionsState();
}

class _ResumeSectionsState extends State<ResumeSectionsScreen> {
  ResumeSections? data;
  Json? pending;
  String? sentNotice;
  final drafts = <String, String>{};
  bool busy = false;
  String? problem;
  bool get active => widget.current?.call() ?? true;
  bool get editable =>
      widget.writable &&
      active &&
      !busy &&
      problem == null &&
      (widget.sent || data != null);

  @override
  void initState() {
    super.initState();
    if (!widget.sent) load();
  }

  Future<void> load() async {
    if (busy || pending != null || !active) return;
    if (widget.sent) {
      setState(() => problem = null);
      return;
    }
    setState(() {
      busy = true;
      problem = null;
    });
    try {
      final result = await widget.api.resumeSections(
        widget.device,
        widget.profile,
        application: widget.application,
        sentLayout: widget.sentLayout,
      );
      if (mounted && active) {
        setState(() {
          data = result;
        });
      }
    } catch (e) {
      if (mounted) {
        setState(() {
          problem = e is LiveError
              ? e.message
              : 'Could not load résumé sections.';
        });
      }
    } finally {
      if (mounted) {
        setState(() {
          busy = false;
        });
      }
    }
  }

  Future<void> change(String action, [String? section, String? title]) async {
    if (!editable) return;
    final revision = data!.revision;
    if (widget.sentLayout && action != 'TITLE') {
      final approved = await showDialog<bool>(
        context: context,
        builder: (ctx) => AlertDialog(
          title: const Text('Update the saved layout?'),
          content: const Text(
            'This affects future exports of this copy only. Nothing will be resent.',
          ),
          actions: [
            TextButton(
              onPressed: () => Navigator.pop(ctx, false),
              child: const Text('Cancel'),
            ),
            FilledButton(
              onPressed: () => Navigator.pop(ctx, true),
              child: const Text('Update layout'),
            ),
          ],
        ),
      );
      if (!mounted ||
          approved != true ||
          !editable ||
          data?.revision != revision) {
        return;
      }
    }
    await send({
      'revision': revision,
      if (widget.sentLayout) 'confirm': true,
      'action': action,
      'section': ?section,
      'title': ?title,
    });
  }

  Future<void> addFromProfile() async {
    final app = widget.application;
    if (app == null || !editable || !widget.addSection || drafts.isNotEmpty) {
      return;
    }
    setState(() => busy = true);
    bool current() =>
        mounted &&
        active &&
        widget.addSection &&
        widget.writable &&
        widget.application == app;
    Json? request;
    try {
      final result = await widget.api.draftSectionChoices(
        widget.device,
        widget.profile,
        app,
      );
      if (!mounted || !current()) return;
      setState(() => busy = false);
      final key = await showDialog<String>(
        context: context,
        builder: (ctx) => SimpleDialog(
          title: const Text('Add from profile'),
          children: [
            if (result.choices.isEmpty)
              const Padding(
                padding: EdgeInsets.all(20),
                child: Text(
                  'No more profile sections are available for this draft.',
                ),
              ),
            for (final entry in result.choices.entries)
              SimpleDialogOption(
                onPressed: () => Navigator.pop(ctx, entry.key),
                child: Text(entry.value),
              ),
            SimpleDialogOption(
              onPressed: () => Navigator.pop(ctx),
              child: const Text('Cancel'),
            ),
          ],
        ),
      );
      if (key == null || !mounted || !current()) return;
      final confirmed = await showDialog<bool>(
        context: context,
        builder: (ctx) => AlertDialog(
          scrollable: true,
          title: Text('Add ${result.choices[key]}?'),
          content: Text(
            key == 'references'
                ? 'This résumé will include your profile references and their contact details, even if the posting does not ask for them. Check that you have permission before sharing.'
                : 'This draft will show the section and use profile wording for missing or blank entries. Existing wording stays. Matching items will leave the omitted list.',
          ),
          actions: [
            TextButton(
              onPressed: () => Navigator.pop(ctx, false),
              child: const Text('Cancel'),
            ),
            FilledButton(
              onPressed: () => Navigator.pop(ctx, true),
              child: const Text('Add to draft'),
            ),
          ],
        ),
      );
      if (confirmed == true && current()) {
        request = {
          'revision': result.revision,
          'section': key,
          'confirm': true,
        };
      }
    } catch (e) {
      if (current()) {
        setState(
          () => problem = e is LiveError
              ? e.message
              : 'Could not load profile sections.',
        );
      }
    } finally {
      if (mounted && busy) setState(() => busy = false);
    }
    if (request != null && current()) await send(request);
  }

  Future<void> createSection({bool item = false}) async {
    final app = widget.application;
    final sent = widget.sent;
    final profile = widget.profile;
    final device = widget.device;
    bool allowed() =>
        widget.sent == sent &&
        widget.profile == profile &&
        widget.device == device &&
        widget.application == app &&
        (item ? widget.addItem : widget.createSection);
    if (app == null || !editable || !allowed() || drafts.isNotEmpty) {
      return;
    }
    setState(() => busy = true);
    try {
      final preview = await widget.api.draftSectionChoices(
        widget.device,
        widget.profile,
        app,
        custom: !item,
        items: item,
        sent: sent,
      );
      if (!mounted || !active || !allowed()) {
        return;
      }
      setState(() => busy = false);
      String? key;
      if (item) {
        key = await showDialog<String>(
          context: context,
          builder: (ctx) => SimpleDialog(
            title: const Text('Choose a custom section'),
            children: [
              if (preview.choices.isEmpty)
                const Padding(
                  padding: EdgeInsets.all(20),
                  child: Text(
                    'No custom section is available. Create a section or restore an omitted inline section first.',
                  ),
                ),
              for (final entry in preview.choices.entries)
                SimpleDialogOption(
                  onPressed: () => Navigator.pop(ctx, entry.key),
                  child: Text(
                    '${entry.value} (${customSectionFormats[preview.formats[entry.key]]})',
                  ),
                ),
              SimpleDialogOption(
                onPressed: () => Navigator.pop(ctx),
                child: const Text('Cancel'),
              ),
            ],
          ),
        );
        if (!mounted || !editable || !allowed() || key == null) return;
      }
      final section = key;
      final result = await Navigator.push<Json>(
        context,
        MaterialPageRoute(
          builder: (_) => section != null
              ? CustomItemForm(
                  item: const {},
                  writable: true,
                  format: preview.formats[section]!,
                  draftTitle: preview.choices[section]!,
                  appendToDraft: true,
                  sent: sent,
                )
              : CustomSectionForm(
                  section: null,
                  writable: true,
                  draftOnly: true,
                  sent: sent,
                ),
        ),
      );
      if (!mounted || !editable || !allowed() || result == null) {
        return;
      }
      await send({
        if (section == null)
          ...result
        else ...{
          'section': section,
          'format': preview.formats[section],
          'item': result,
        },
        'revision': preview.revision,
        'confirm': true,
      });
    } catch (e) {
      if (mounted && active) {
        setState(
          () => problem = e is LiveError
              ? e.message
              : sent
              ? 'Could not load the saved copy.'
              : 'Could not load this draft.',
        );
      }
    } finally {
      if (mounted && busy) setState(() => busy = false);
    }
  }

  Future<void> editHeader() async {
    final app = widget.application;
    final profile = widget.profile;
    final device = widget.device;
    bool current() =>
        mounted &&
        active &&
        (widget.sent || widget.entries.header) &&
        widget.writable &&
        widget.device == device &&
        widget.profile == profile &&
        widget.application == app;
    if (app == null || !current() || !editable || drafts.isNotEmpty) return;
    setState(() => busy = true);
    try {
      final preview = await widget.api.draftHeader(
        device,
        profile,
        app,
        sent: widget.sent,
      );
      if (!mounted || !current()) return;
      setState(() => busy = false);
      final edit = await Navigator.push<Json>(
        context,
        MaterialPageRoute(
          builder: (_) => DraftHeaderForm(preview: preview, sent: widget.sent),
        ),
      );
      if (edit != null && current() && editable) {
        await send({'revision': preview.revision, 'confirm': true, ...edit});
      }
    } catch (e) {
      if (current()) {
        setState(
          () => problem = e is LiveError
              ? e.message
              : 'Could not load the résumé header.',
        );
      }
    } finally {
      if (mounted && busy) setState(() => busy = false);
    }
  }

  bool entryEnabled(DraftEntryAction action) {
    return (widget.sent && action == DraftEntryAction.edit) ||
        action.enabled(widget.entries);
  }

  Future<void> entryAction(DraftEntryAction action) async {
    final app = widget.application;
    final profile = widget.profile;
    final device = widget.device;
    final sent = widget.sent;
    bool current() =>
        mounted &&
        active &&
        widget.application == app &&
        widget.device == device &&
        widget.profile == profile &&
        widget.sent == sent &&
        widget.writable &&
        entryEnabled(action);
    if (app == null || !editable || !current() || drafts.isNotEmpty) return;
    setState(() => busy = true);
    try {
      final result = await widget.api.draftEntryChoices(
        device,
        profile,
        app,
        action,
        sent: sent,
      );
      if (!mounted || !current()) return;
      setState(() => busy = false);
      if (action == DraftEntryAction.sync) {
        final take = await reviewProfileSync(
          context,
          result.choices,
          sent: sent,
        );
        if (take != null && mounted && current() && editable) {
          await send({
            'revision': result.revision,
            'confirm': true,
            'take': take,
          });
        }
        return;
      }
      final choice = await showDialog<DraftEntryChoice>(
        context: context,
        builder: (ctx) => SimpleDialog(
          title: Text(action.label),
          children: [
            if (result.choices.isEmpty)
              Padding(
                padding: const EdgeInsets.all(20),
                child: Text(
                  action == DraftEntryAction.skills
                      ? 'No roles or projects with linked skills on this résumé.'
                      : action == DraftEntryAction.edit
                      ? 'No entries with editable details on this résumé.'
                      : action == DraftEntryAction.push
                      ? 'No eligible private entries. Check verification notes and profile field limits.'
                      : sent
                      ? 'No missing entries or changed built-in details.'
                      : 'No missing entries or changed built-in details. Use Add from profile for an inline section.',
                ),
              ),
            for (final c in result.choices)
              SimpleDialogOption(
                onPressed: () => Navigator.pop(ctx, c),
                child: Text(switch (c.mode) {
                  'ADD' => 'Add · ${c.name}',
                  'UPDATE' => 'Update · ${c.name}',
                  _ => c.name,
                }),
              ),
            SimpleDialogOption(
              onPressed: () => Navigator.pop(ctx),
              child: const Text('Cancel'),
            ),
          ],
        ),
      );
      if (!mounted || !current() || choice == null) return;
      if (action == DraftEntryAction.skills) {
        final skills = await chooseEntrySkills(context, choice, sent: sent);
        if (skills != null && mounted && current() && editable) {
          await send({
            'revision': result.revision,
            'confirm': true,
            'unitId': choice.key,
            'skills': skills,
          });
        }
        return;
      }
      Json? entry;
      String? skillsRevision;
      List<String>? selection;
      final share = action == DraftEntryAction.push;
      if (action == DraftEntryAction.add || action == DraftEntryAction.edit) {
        DraftEntryChoice? linked;
        if (action == DraftEntryAction.edit &&
            widget.entries.combined &&
            widget.entries.skills &&
            const {
              'experience',
              'volunteering',
              'projects',
            }.contains(choice.mode)) {
          setState(() => busy = true);
          try {
            final preview = await widget.api.draftEntryChoices(
              device,
              profile,
              app,
              DraftEntryAction.skills,
              sent: sent,
            );
            skillsRevision = preview.revision;
            for (final item in preview.choices) {
              if (item.key == choice.key) linked = item;
            }
          } on LiveError catch (e) {
            // Older copies can have editable titles without a saved layout.
            // No skill change has been requested at this point.
            if (!sent || e.status != 409) rethrow;
          }
          if (!mounted || !current()) return;
          setState(() => busy = false);
        }
        entry = await Navigator.push<Json>(
          context,
          MaterialPageRoute(
            builder: (_) =>
                DraftEntryForm(choice: choice, skills: linked, sent: sent),
          ),
        );
        if (entry == null) return;
        selection = entry.remove('skills') as List<String>?;
      } else {
        final confirmed = await showDialog<bool>(
          context: context,
          builder: (ctx) => AlertDialog(
            scrollable: true,
            title: Text(choice.name),
            content: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text(choice.detail),
                const SizedBox(height: 16),
                Text(
                  share
                      ? choice.key.startsWith('custom-inline:')
                            ? 'Copy every line shown above into a new shared section? Other applications may use it. Restoring this résumé will leave the shared section in place.'
                            : 'Copy this entry and its current wording to the shared profile? Other applications may use it. Restoring the résumé will not remove the shared entry.'
                      : choice.mode == 'UPDATE'
                      ? 'Replace this entry’s details, including any manual changes, with the profile version? The résumé keeps its wording.'
                      : sent
                      ? 'Add this entry to the saved copy and replace any omitted wording? Manual details stay in place. Hidden sections stay hidden. Nothing will be resent.'
                      : 'Add this profile entry to the draft? This shows its section and replaces omitted wording. Manually edited details stay in place.',
                ),
              ],
            ),
            actions: [
              TextButton(
                onPressed: () => Navigator.pop(ctx, false),
                child: const Text('Cancel'),
              ),
              FilledButton(
                onPressed: () => Navigator.pop(ctx, true),
                child: Text(
                  share
                      ? choice.key.startsWith('custom-inline:')
                            ? 'Copy all lines'
                            : 'Copy entry'
                      : choice.mode == 'UPDATE'
                      ? 'Update details'
                      : sent
                      ? 'Add to saved copy'
                      : 'Add to draft',
                ),
              ),
            ],
          ),
        );
        if (confirmed != true) return;
      }
      if (!current() || !editable) return;
      await send({
        'revision': result.revision,
        'confirm': true,
        'entry': ?entry,
        if (selection != null) ...{
          'skills': selection,
          'skillsRevision': skillsRevision,
        },
        if (action == DraftEntryAction.add)
          'section': choice.key
        else
          'unitId': choice.key,
        if (share) 'share': true,
      });
    } catch (e) {
      if (current()) {
        setState(
          () => problem = e is LiveError
              ? e.message
              : 'Could not load résumé entries.',
        );
      }
    } finally {
      if (mounted && busy) setState(() => busy = false);
    }
  }

  Future<void> send(Json body) async {
    if (busy || !widget.writable || !active) return;
    setState(() {
      busy = true;
      problem = null;
      pending = body;
      sentNotice = null;
    });
    try {
      widget.onWrite?.call();
      if (body.containsKey('header') || body['useProfile'] == true) {
        if ((!widget.sent && !widget.entries.header) ||
            widget.application == null) {
          throw const FormatException();
        }
        await widget.api.saveDraftHeader(
          widget.device,
          widget.profile,
          widget.application!,
          body,
          sent: widget.sent,
        );
      } else if (body.containsKey('entry') ||
          body.containsKey('unitId') ||
          body.containsKey('take')) {
        final combined = body.containsKey('skillsRevision');
        if (combined && (!widget.entries.combined || !widget.entries.skills)) {
          throw const FormatException();
        }
        final action = combined
            ? DraftEntryAction.edit
            : body.containsKey('take')
            ? DraftEntryAction.sync
            : body.containsKey('skills')
            ? DraftEntryAction.skills
            : body.containsKey('entry') && body.containsKey('unitId')
            ? DraftEntryAction.edit
            : body.containsKey('entry')
            ? DraftEntryAction.add
            : body['share'] == true
            ? DraftEntryAction.push
            : DraftEntryAction.pull;
        if (!entryEnabled(action) || widget.application == null) {
          throw const FormatException();
        }
        await widget.api.saveDraftEntry(
          widget.device,
          widget.profile,
          widget.application!,
          action,
          body,
          sent: widget.sent,
        );
      } else if (body['confirm'] == true && !widget.sentLayout) {
        final allowed = body.containsKey('item')
            ? body.containsKey('section')
                  ? widget.addItem
                  : widget.createSection
            : widget.addSection;
        if (!allowed || widget.application == null) {
          throw const FormatException();
        }
        await widget.api.addDraftSection(
          widget.device,
          widget.profile,
          widget.application!,
          body,
          sent: widget.sent,
        );
      } else {
        await widget.api.saveResumeSection(
          widget.device,
          widget.profile,
          body,
          application: widget.application,
          sentLayout: widget.sentLayout,
        );
      }
    } catch (e) {
      if (!mounted) return;
      setState(() {
        busy = false;
        if (e is LiveError &&
            [400, 401, 403, 404, 409, 413, 422].contains(e.status)) {
          pending = null;
          problem = e.status == 409
              ? body['confirm'] == true
                    ? widget.sent || widget.sentLayout
                          ? 'The saved copy changed, is incomplete, or is busy. Review it again before editing.'
                          : 'The profile or draft changed, or another edit is in progress. Reload before continuing.'
                    : 'The layout changed. Reload before making another change.'
              : e.message;
        } else {
          problem =
              'Save unconfirmed. Retry the same change or reopen to check the saved layout.';
        }
      });
      return;
    }
    if (!mounted) return;
    setState(() {
      busy = false;
      pending = null;
      if (body['action'] == 'TITLE') drafts.remove(body['section']);
      if (widget.sent) {
        sentNotice = body['share'] == true
            ? 'Copied to the shared profile. Nothing was resent.'
            : 'Sent copy updated. Nothing was resent.';
      }
      data = null;
    });
    await load();
  }

  Future<void> followBase() async {
    if (!editable || data?.followsBase != false) return;
    final reset = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: const Text('Follow the base résumé?'),
        scrollable: true,
        content: const Text(
          'This replaces the draft’s section order, headings, visibility, link labels and skill choices with the profile layout. Manually added references may disappear. The document text stays intact.',
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(ctx, false),
            child: const Text('Cancel'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(ctx, true),
            child: const Text('Follow base'),
          ),
        ],
      ),
    );
    if (mounted && reset == true && editable) await change('FOLLOW');
  }

  Future<void> rename(ResumeSectionRow row) async {
    var value = drafts[row.key] ?? row.title;
    final title = await showDialog<String>(
      context: context,
      barrierDismissible: false,
      builder: (ctx) => StatefulBuilder(
        builder: (ctx, update) => AlertDialog(
          scrollable: true,
          title: Text('Rename ${row.name}'),
          content: TextFormField(
            initialValue: value,
            autofocus: true,
            maxLength: 100,
            decoration: InputDecoration(
              labelText: 'Heading',
              helperText: 'Leave blank to use ${row.name}.',
              helperMaxLines: 3,
              errorText: value.runes.length > 100
                  ? 'Use at most 100 characters.'
                  : null,
            ),
            onChanged: (text) => update(() {
              value = text;
            }),
          ),
          actions: [
            TextButton(
              onPressed: () => Navigator.pop(ctx),
              child: const Text('Cancel'),
            ),
            FilledButton(
              onPressed: value.runes.length > 100
                  ? null
                  : () => Navigator.pop(ctx, value.trim()),
              child: const Text('Save heading'),
            ),
          ],
        ),
      ),
    );
    if (!mounted || title == null || !editable) return;
    if (title == row.title) {
      setState(() {
        drafts.remove(row.key);
      });
      return;
    }
    drafts[row.key] = title;
    await change('TITLE', row.key, title);
  }

  Future<void> leave() async {
    final close = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: const Text('Leave résumé sections?'),
        content: Text(
          pending == null
              ? 'Unsaved headings will be discarded.'
              : 'The last change may have been saved. Reopen to check before editing again.',
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(ctx, false),
            child: const Text('Stay'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(ctx, true),
            child: const Text('Leave'),
          ),
        ],
      ),
    );
    if (mounted && close == true) Navigator.pop(context);
  }

  List<Widget> group(String name, List<ResumeSectionRow> rows) {
    if (rows.isEmpty) return [];
    return [
      Padding(
        padding: const EdgeInsets.only(top: 18, bottom: 8),
        child: Text(name, style: Theme.of(context).textTheme.titleMedium),
      ),
      for (var i = 0; i < rows.length; i++)
        tile(rows[i], i > 0, i + 1 < rows.length),
    ];
  }

  Widget tile(ResumeSectionRow row, bool up, bool down) {
    final label = row.title.isEmpty ? row.name : row.title;
    return Column(
      key: ValueKey(row.key),
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Text(label, style: Theme.of(context).textTheme.titleSmall),
        if (row.title.isNotEmpty) Text('Default: ${row.name}'),
        if (drafts.containsKey(row.key))
          Text(
            'Unsaved: ${drafts[row.key]!.isEmpty ? row.name : drafts[row.key]}',
          ),
        if (widget.writable)
          Wrap(
            children: [
              if (!row.hidden) ...[
                IconButton(
                  tooltip: 'Move $label up',
                  onPressed: editable && up
                      ? () => change('UP', row.key)
                      : null,
                  icon: const Icon(Icons.arrow_upward),
                ),
                IconButton(
                  tooltip: 'Move $label down',
                  onPressed: editable && down
                      ? () => change('DOWN', row.key)
                      : null,
                  icon: const Icon(Icons.arrow_downward),
                ),
              ],
              if (!row.key.startsWith('custom:'))
                IconButton(
                  tooltip: 'Rename $label',
                  onPressed: editable ? () => rename(row) : null,
                  icon: const Icon(Icons.edit_outlined),
                ),
              IconButton(
                tooltip: row.hidden ? 'Show $label' : 'Hide $label',
                onPressed: editable
                    ? () => change(row.hidden ? 'SHOW' : 'HIDE', row.key)
                    : null,
                icon: Icon(
                  row.hidden
                      ? Icons.visibility_outlined
                      : Icons.visibility_off_outlined,
                ),
              ),
            ],
          ),
        const Divider(),
      ],
    );
  }

  @override
  Widget build(BuildContext context) {
    final state = data;
    return PopScope<void>(
      canPop: !busy && pending == null && drafts.isEmpty,
      onPopInvokedWithResult: (didPop, _) {
        if (!didPop && !busy) leave();
      },
      child: Scaffold(
        appBar: AppBar(
          title: Text(
            widget.sentLayout
                ? 'Saved résumé layout'
                : widget.sent
                ? 'Edit sent copy'
                : widget.application == null
                ? 'Résumé sections'
                : 'Draft sections',
          ),
        ),
        body: SafeArea(
          child: Column(
            children: [
              if (busy) const LinearProgressIndicator(),
              if (!active)
                const Text('Connection changed. Reopen the section editor.'),
              if (problem != null && active)
                Padding(
                  padding: const EdgeInsets.all(12),
                  child: Column(
                    children: [
                      Semantics(liveRegion: true, child: Text(problem!)),
                      if (pending == null)
                        OutlinedButton(
                          onPressed: load,
                          child: Text(
                            widget.sent ? 'Review again' : 'Reload sections',
                          ),
                        )
                      else if (widget.writable)
                        FilledButton(
                          onPressed: () => send(pending!),
                          child: const Text('Retry same change'),
                        ),
                    ],
                  ),
                ),
              if (widget.sent && active)
                Expanded(
                  child: ListView(
                    padding: const EdgeInsets.all(20),
                    children: [
                      if (sentNotice != null)
                        Semantics(liveRegion: true, child: Text(sentNotice!)),
                      Text(
                        widget.name,
                        style: Theme.of(context).textTheme.headlineSmall,
                      ),
                      const SizedBox(height: 12),
                      Text(
                        widget.entries.push
                            ? 'Edits affect the saved copy and future exports. Only Copy to shared profile changes your profile. Delivery settings stay unchanged. Nothing will be resent.'
                            : 'Changes affect this application’s saved copy and future exports. The original delivery settings and shared profile stay unchanged. Nothing will be resent.',
                      ),
                      const SizedBox(height: 16),
                      if (widget.allowSentLayout)
                        OutlinedButton.icon(
                          onPressed: editable
                              ? () => Navigator.push<void>(
                                  context,
                                  MaterialPageRoute<void>(
                                    builder: (_) => ResumeSectionsScreen(
                                      api: widget.api,
                                      device: widget.device,
                                      profile: widget.profile,
                                      application: widget.application,
                                      name: widget.name,
                                      writable: widget.writable,
                                      sentLayout: true,
                                      current: widget.current,
                                      onWrite: widget.onWrite,
                                    ),
                                  ),
                                )
                              : null,
                          icon: const Icon(Icons.view_list_outlined),
                          label: const Text('Saved résumé layout'),
                        ),
                      OutlinedButton.icon(
                        onPressed: editable ? editHeader : null,
                        icon: const Icon(Icons.edit),
                        label: const Text('Edit résumé header'),
                      ),
                      for (final action in DraftEntryAction.values)
                        if (entryEnabled(action))
                          OutlinedButton.icon(
                            onPressed: editable
                                ? () => entryAction(action)
                                : null,
                            icon: Icon(switch (action) {
                              DraftEntryAction.add => Icons.add,
                              DraftEntryAction.pull => Icons.download_outlined,
                              DraftEntryAction.push => Icons.upload_outlined,
                              _ => Icons.edit,
                            }),
                            label: Text(action.label),
                          ),
                      if (widget.createSection)
                        OutlinedButton.icon(
                          onPressed: editable ? createSection : null,
                          icon: const Icon(Icons.add),
                          label: const Text('New section for this copy'),
                        ),
                      if (widget.addItem)
                        OutlinedButton.icon(
                          onPressed: editable
                              ? () => createSection(item: true)
                              : null,
                          icon: const Icon(Icons.add),
                          label: const Text('Add item to custom section'),
                        ),
                    ],
                  ),
                ),
              if (!widget.sent && state != null && active)
                Expanded(
                  child: ListView(
                    padding: const EdgeInsets.all(20),
                    children: [
                      Text(
                        widget.name,
                        style: Theme.of(context).textTheme.headlineSmall,
                      ),
                      if (state.followsBase != null && !widget.sentLayout) ...[
                        Text(
                          state.followsBase!
                              ? 'This draft follows the base résumé. Changes here apply only to this draft.'
                              : 'This draft has its own section layout.',
                        ),
                        if (widget.writable && widget.entries.header)
                          OutlinedButton.icon(
                            onPressed: editable && drafts.isEmpty
                                ? editHeader
                                : null,
                            icon: const Icon(Icons.edit),
                            label: const Text('Edit résumé header'),
                          ),
                        for (final action in DraftEntryAction.values)
                          if (widget.writable && action.enabled(widget.entries))
                            OutlinedButton.icon(
                              onPressed: editable && drafts.isEmpty
                                  ? () => entryAction(action)
                                  : null,
                              icon: Icon(switch (action) {
                                DraftEntryAction.add => Icons.add,
                                DraftEntryAction.edit => Icons.edit,
                                DraftEntryAction.skills => Icons.check,
                                DraftEntryAction.sync =>
                                  Icons.download_outlined,
                                DraftEntryAction.pull =>
                                  Icons.download_outlined,
                                DraftEntryAction.push => Icons.upload_outlined,
                              }),
                              label: Text(action.label),
                            ),
                        if (widget.writable && widget.addSection)
                          OutlinedButton.icon(
                            onPressed: editable && drafts.isEmpty
                                ? addFromProfile
                                : null,
                            icon: const Icon(Icons.add),
                            label: const Text('Add from profile'),
                          ),
                        if (widget.writable && widget.createSection)
                          OutlinedButton.icon(
                            onPressed: editable && drafts.isEmpty
                                ? createSection
                                : null,
                            icon: const Icon(Icons.add),
                            label: const Text('New section for this draft'),
                          ),
                        if (widget.writable && widget.addItem)
                          OutlinedButton.icon(
                            onPressed: editable && drafts.isEmpty
                                ? () => createSection(item: true)
                                : null,
                            icon: const Icon(Icons.playlist_add),
                            label: const Text('Add item to custom section'),
                          ),
                        if (widget.writable && !state.followsBase!)
                          OutlinedButton(
                            onPressed: editable && drafts.isEmpty
                                ? followBase
                                : null,
                            child: const Text('Use base résumé layout'),
                          ),
                      ],
                      if (widget.sentLayout)
                        const Text(
                          'Changes affect future exports of this saved copy. Hidden sections keep their content. Nothing will be resent.',
                        )
                      else if (widget.writable)
                        const Text(
                          'Changes save immediately. Hiding a section keeps its content. Sent copies stay unchanged.',
                        )
                      else
                        const Text('This connection is read-only.'),
                      if (state.rows.isEmpty)
                        Text(
                          widget.application == null
                              ? 'Fill in your profile to add sections.'
                              : 'This résumé has no sections to arrange.',
                        ),
                      ...group(
                        state.split ? 'Main column' : 'On your résumé',
                        state.rows
                            .where((r) => !r.hidden && !r.sidebar)
                            .toList(),
                      ),
                      ...group(
                        'Sidebar',
                        state.rows
                            .where((r) => !r.hidden && r.sidebar)
                            .toList(),
                      ),
                      ...group(
                        'Hidden sections',
                        state.rows.where((r) => r.hidden).toList(),
                      ),
                      SwitchListTile(
                        contentPadding: EdgeInsets.zero,
                        title: const Text(
                          'Show skills under roles and projects',
                        ),
                        value: state.entrySkills,
                        onChanged: editable
                            ? (v) => change(v ? 'SHOW_SKILLS' : 'HIDE_SKILLS')
                            : null,
                      ),
                      SwitchListTile(
                        contentPadding: EdgeInsets.zero,
                        title: const Text('Print link addresses'),
                        subtitle: const Text(
                          'Use website addresses in place of contact labels.',
                        ),
                        value: state.addresses,
                        onChanged: editable
                            ? (v) => change(v ? 'ADDRESS' : 'LABEL')
                            : null,
                      ),
                    ],
                  ),
                ),
            ],
          ),
        ),
      ),
    );
  }
}
