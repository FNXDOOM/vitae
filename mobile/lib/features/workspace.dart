import 'package:flutter/material.dart';
import 'package:url_launcher/url_launcher.dart';

import '../data/live_api.dart';
import 'workspace_agent.dart';
import 'workspace_facts.dart';
import 'workspace_postings.dart';
import 'workspace_preferences.dart';
import 'workspace_records.dart';
import 'workspace_tracking.dart';

const workspaceLabels = {
  'jump': 'Jump to',
  'applications': 'Manage applications',
  'facts': 'Shared facts',
  'gap': 'Add a missing skill',
  'postings': 'Posting library',
  'startups': 'Startups',
  'agent': 'Recurring searches',
  'preferences': 'Dashboard and search settings',
};

typedef _Pending = ({Json body, String key, Json? removed});

class WorkspaceScreen extends StatefulWidget {
  const WorkspaceScreen({
    super.key,
    required this.api,
    required this.device,
    required this.profile,
    required this.area,
    required this.capabilities,
    this.application = '',
    this.subject = '',
  });
  final LiveApi api;
  final Device device;
  final String profile, area, application, subject;
  final Json capabilities;
  @override
  State<WorkspaceScreen> createState() => _WorkspaceState();
}

class _WorkspaceState extends State<WorkspaceScreen> {
  Json? view, undo;
  _Pending? pending;
  String? error;
  String query = '';
  bool busy = false;
  bool get readable =>
      widget.capabilities['workspace.${widget.area}.read'] == true;
  bool get writable =>
      readable &&
      widget.capabilities['workspace.${widget.area}.change'] == true;
  bool get destructive =>
      writable &&
      widget.capabilities['workspace.${widget.area}.delete'] == true;
  @override
  void initState() {
    super.initState();
    if (readable) {
      load();
    } else {
      error = 'This section is unavailable.';
    }
  }

  Future<void> load() async {
    if (!readable || busy || pending != null) return;
    setState(() {
      busy = true;
      error = null;
      view = null;
    });
    try {
      final fresh = await widget.api.readWorkspace(
        widget.device,
        widget.profile,
        widget.area,
        application: widget.application,
        query: query,
      );
      if (mounted) setState(() => view = fresh);
    } catch (e) {
      if (mounted) {
        setState(
          () => error = e is LiveError
              ? e.message
              : 'Could not load this section.',
        );
      }
    } finally {
      if (mounted) setState(() => busy = false);
    }
  }

  void submit(Json fields) {
    if (!writable || busy || pending != null || view == null) return;
    final facts = widget.area == 'facts';
    final action = fields['action'];
    if (!destructive &&
        (action == 'DELETE' ||
            action == 'DELETE_SEARCH' ||
            action == 'REMOVE' && !facts)) {
      return;
    }
    final key = draftKey();
    Json? removed;
    if (facts && action == 'REMOVE') {
      final item = (view!['items'] as List).cast<Json>().singleWhere(
        (row) => row['id'] == fields['id'],
      );
      removed = {
        'id': item['id'],
        'text': item['text'],
        'sort': item['sort'],
        'removalKey': key,
      };
    }
    if (facts && action == 'UNDO' && undo == null) return;
    send((
      body: {
        ...fields,
        if (facts && action == 'UNDO') ...undo!,
        'revision': view!['revision'],
      },
      key: key,
      removed: removed,
    ));
  }

  Future<void> send(_Pending change) async {
    if (!writable || busy || (pending != null && pending != change)) return;
    setState(() {
      busy = true;
      error = null;
    });
    try {
      await widget.api.writeWorkspace(
        widget.device,
        widget.profile,
        widget.area,
        widget.application,
        change.body,
        change.key,
      );
    } catch (e) {
      if (!mounted) return;
      setState(() {
        busy = false;
        view = null;
        if (e is LiveError &&
            e.status >= 400 &&
            e.status < 500 &&
            e.status != 408 &&
            e.status != 429) {
          pending = null;
          error = e.status == 409
              ? 'The list changed or is busy. Reload and review it before trying again.'
              : e.message;
        } else {
          pending = change;
          error =
              'Change unconfirmed. Retry the same request or go back and check the saved records.';
        }
      });
      return;
    }
    if (!mounted) return;
    if (change.removed != null) undo = change.removed;
    if (change.body['action'] == 'UNDO') undo = null;
    pending = null;
    busy = false;
    await load();
  }

  Widget panel(Json data) {
    switch (widget.area) {
      case 'facts':
        return FactsPanel(
          data: {...data, 'undo': undo != null},
          writable: writable,
          destructive: false,
          submit: submit,
        );
      case 'preferences':
        return PreferencesPanel(
          data: data,
          writable: writable,
          destructive: false,
          submit: submit,
        );
      case 'gap':
        return GapPanel(
          data: data,
          writable: writable,
          destructive: false,
          submit: submit,
        );
      case 'agent':
        return AgentPanel(
          checkCoverage: () => openWeb('settings', {'section': 'agent'}),
          data: data,
          writable: writable,
          destructive: destructive,
          submit: submit,
        );
      case 'applications':
        return ApplicationsPanel(
          data: data,
          writable: writable,
          destructive: destructive,
          submit: submit,
        );
      case 'startups':
        return StartupsPanel(
          data: data,
          writable: writable,
          destructive: destructive,
          submit: submit,
        );
      case 'postings':
        return PostingsPanel(
          openWebReading: () => openWeb('new'),
          data: data,
          writable: writable,
          destructive: destructive,
          submit: submit,
        );
      default:
        return jumpResults(data);
    }
  }

  Future<void> openWeb(String path, [Map<String, String>? params]) async {
    final uri = widget.device.origin.replace(
      pathSegments: path.split('/'),
      queryParameters: params,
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

  Widget jumpResults(Json data) {
    final items = (data['items'] as List).cast<Json>();
    const destinations = {
      'Dashboard': '',
      'Applications': 'applications',
      'Positions': 'jobs',
      'Profile': 'profile',
      'Settings': 'settings',
      'New application': 'new',
      'Startups': 'startups',
      'Job agent': 'agent',
      'Inbox': 'inbox',
      'Base resume': 'resume',
      'Usage': 'usage',
    };
    const sections = {
      'profile': {
        'basics': 'Basics',
        'summary': 'Headline and summary',
        'experience': 'Experience',
        'volunteering': 'Volunteering',
        'projects': 'Projects',
        'education': 'Education',
        'certifications': 'Certifications',
        'publications': 'Publications',
        'references': 'References',
        'skills': 'Skills',
        'languages': 'Languages',
        'facts': 'Facts about me',
      },
      'settings': {
        'ai': 'AI provider',
        'documents': 'Documents',
        'prompts': 'Prompts',
        'scoring': 'Scoring',
        'jobs': 'Job search',
        'agent': 'Job agent',
        'google': 'Google',
        'notifications': 'Notifications',
        'connector': 'MCP connector',
        'data': 'Data and backups',
        'about': 'About',
      },
    };
    final words = query.toLowerCase().trim().split(RegExp(r'\s+'));
    bool match(String value) => words.every(value.toLowerCase().contains);
    final sectionMatches = [
      if (query.trim().isNotEmpty)
        for (final page in sections.entries)
          for (final section
              in page.value.entries.where((s) => match(s.value)).take(6))
            (page.key, section.key, section.value),
    ];
    final matches = destinations.entries.where((e) => match(e.key));
    return Column(
      children: [
        if (items.isEmpty && matches.isEmpty && sectionMatches.isEmpty)
          const Text('No matching records.'),
        for (final d in matches)
          ListTile(
            title: Text(d.key),
            trailing: const Icon(Icons.open_in_new),
            onTap: () =>
                openWeb(d.value, d.value == 'new' ? {'fresh': '1'} : null),
          ),
        for (final (page, id, label) in sectionMatches)
          ListTile(
            title: Text(label),
            subtitle: Text(page == 'profile' ? 'Profile section' : 'Settings'),
            trailing: const Icon(Icons.open_in_new),
            onTap: () => openWeb(page, {
              'section': id,
              if (page == 'profile') 'profile': widget.profile,
            }),
          ),
        for (final item in items)
          ListTile(
            title: Text(item['label'] as String),
            subtitle: Text(
              [
                item['group'],
                if (item['archived'] == true) 'Archived',
                if (item['saved'] == true) 'Saved',
              ].join(' · '),
            ),
            trailing: const Icon(Icons.open_in_new),
            onTap: () {
              switch (item['group']) {
                case 'Profiles':
                  openWeb('profile', {'profile': item['id'] as String});
                case 'Positions':
                  openWeb('jobs', {
                    'show': item['saved'] == true ? 'saved' : 'new',
                    'focus': '${item['source']}:${item['externalId']}',
                  });
                case 'Applications':
                case 'Recent applications':
                  final id = item['id'] as String;
                  if (!id.contains('/') && id != '.' && id != '..') {
                    openWeb('applications/$id');
                  }
              }
            },
          ),
      ],
    );
  }

  @override
  Widget build(BuildContext context) {
    final current = view;
    final retry = pending;
    return PopScope<void>(
      canPop: !busy || current == null && retry == null,
      child: Scaffold(
        appBar: AppBar(
          title: Text(
            widget.application.isEmpty
                ? workspaceLabels[widget.area]!
                : 'Application facts',
          ),
        ),
        body: SafeArea(
          child: ListView(
            padding: const EdgeInsets.all(16),
            children: [
              if (widget.subject.isNotEmpty)
                Padding(
                  padding: const EdgeInsets.only(bottom: 12),
                  child: Text(
                    widget.subject,
                    style: Theme.of(context).textTheme.titleMedium,
                  ),
                ),
              if (widget.area == 'applications' &&
                  writable &&
                  widget.capabilities['applications.create'] == true &&
                  current != null)
                OutlinedButton.icon(
                  icon: const Icon(Icons.add),
                  label: const Text('Track an application'),
                  onPressed: busy
                      ? null
                      : () async {
                          final saved = await Navigator.push<bool>(
                            context,
                            MaterialPageRoute(
                              builder: (_) => WorkspaceTracking(
                                api: widget.api,
                                device: widget.device,
                                profile: widget.profile,
                                capabilities: widget.capabilities,
                                subject: widget.subject,
                              ),
                            ),
                          );
                          if (mounted && saved == true) await load();
                        },
                ),
              if (widget.area == 'jump' && readable)
                TextField(
                  maxLength: 200,
                  textInputAction: TextInputAction.search,
                  decoration: InputDecoration(
                    labelText: 'Search Vitae',
                    suffixIcon: IconButton(
                      icon: const Icon(Icons.search),
                      tooltip: 'Search',
                      onPressed: busy ? null : load,
                    ),
                  ),
                  readOnly: busy,
                  onChanged: (v) => query = v,
                  onSubmitted: (_) => load(),
                ),
              if (busy) const LinearProgressIndicator(),
              if (error != null) ...[
                Text(
                  error!,
                  style: TextStyle(color: Theme.of(context).colorScheme.error),
                ),
                if (!readable)
                  const SizedBox.shrink()
                else if (retry != null)
                  FilledButton(
                    onPressed: busy ? null : () => send(retry),
                    child: const Text('Retry same request'),
                  )
                else
                  OutlinedButton(
                    onPressed: busy ? null : load,
                    child: const Text('Reload'),
                  ),
              ],
              if (current != null)
                AbsorbPointer(absorbing: busy, child: panel(current)),
            ],
          ),
        ),
      ),
    );
  }
}
