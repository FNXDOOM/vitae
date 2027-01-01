import 'dart:async';

import 'package:flutter/foundation.dart' show kIsWeb;
import 'package:flutter/material.dart';
import 'package:url_launcher/url_launcher.dart';
import 'reply_editor.dart';
import 'application_delivery.dart';
import 'message_draft.dart';
import 'connected_apps.dart';
import 'writing_settings.dart';
import 'notification_channels.dart';
import 'notification_log.dart';
import 'notification_preferences.dart';
import 'writing_guidance.dart';

import '../data/demo_data.dart';
import '../data/live_api.dart';
import '../data/live_dashboard.dart';
import '../data/position.dart';
import '../data/search_receipt_store.dart';
import 'live_positions.dart';
import 'portal_search.dart';
import 'pdf_proof.dart';
import 'pdf_archive.dart';
import 'live_activity.dart';
import 'live_details_editor.dart';
import 'saved_mail.dart';
import 'settings_screen.dart';
import 'agent_review.dart';
import 'profile_skills.dart';
import 'asked_skills.dart';
import 'profile_target.dart';
import 'resume_settings.dart';
import 'resume_sections.dart';
import 'theme_library.dart';
import 'profile_management.dart';
import 'workspace.dart';
import 'workspace_tracking.dart';
import 'profile_basics.dart';
import 'profile_photo.dart';
import 'profile_languages.dart';
import 'profile_experience.dart';
import 'profile_entries.dart';
import 'custom_sections.dart';
import '../data/regeneration_attempt_store.dart';
import '../design/tokens.dart';
import '../design/widgets.dart';
import 'file_cabinet_screen.dart';
import 'live_documents_view.dart';
import 'schedule_interview.dart';
import 'daybook_screen.dart';
import 'week_ahead_screen.dart';

enum _Section { track, docs, week, today, inbox, find }

class LiveScreen extends StatefulWidget {
  const LiveScreen({
    super.key,
    this.apiFactory,
    this.openProofRoom = false,
    this.browserOrigin,
  });

  final String? browserOrigin;
  final bool openProofRoom;
  final LiveApi Function(String server)? apiFactory;

  @override
  State<LiveScreen> createState() => _LiveScreenState();
}

class _LiveScreenState extends State<LiveScreen> with WidgetsBindingObserver {
  bool get _browser => widget.browserOrigin != null;
  final _server = TextEditingController();
  final _regenerationStore = RegenerationAttemptStore();
  final _detailsScope = ValueNotifier<_LiveDetailsScope?>(null);
  int _detailsGeneration = 0;
  Completer<void>? _basePreview;
  Completer<void>? _archive;
  void _invalidateArchive() {
    _archive?.complete();
    _archive = null;
  }

  void _invalidateBasePreview() {
    _basePreview?.complete();
    _basePreview = null;
  }

  LiveApi? _api;
  Pairing? _pairing;
  Device? _device;
  Timer? _timer;
  bool _busy = false, _ready = false, _active = true;
  String? _error, _profile;
  String? _pendingSelection;
  Map<String, String> _profiles = {};
  Json _capabilities = {};
  List<ApplicationItem> _items = [];
  late _Section _section = widget.openProofRoom
      ? _Section.docs
      : _Section.track;
  bool get _proofRoom => _section == _Section.docs;
  LiveDashboard? _dashboard;
  List<InboxHeader>? _inbox;
  PositionPage? _positions;
  bool _saved = false;
  String? _after;
  final _positionKeys = <(String, String, String), String>{};
  List<_Section> get _sections => [
    _Section.track,
    _Section.docs,
    _Section.week,
    if (_capabilities['dashboard.read'] == true) _Section.today,
    if (_capabilities['inbox.read'] == true &&
        _capabilities['gmail.read'] == true)
      _Section.inbox,
    if (_capabilities['positions.read'] == true) _Section.find,
  ];
  String _period = 'all';

  void _navigate(_Section section) {
    if (_busy || section == _section) return;
    setState(() {
      _section = section;
      _dashboard = null;
      _inbox = null;
      _positions = null;
      _after = null;
    });
    if (section == _Section.today ||
        section == _Section.inbox ||
        section == _Section.find) {
      unawaited(_run(_sync));
    }
  }

  (String, String, String)? _lastDraft;
  String? _retryKey;

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addObserver(this);
    _run(_restore);
  }

  @override
  void dispose() {
    _invalidateArchive();
    _invalidateBasePreview();
    WidgetsBinding.instance.removeObserver(this);
    _detailsGeneration += 1;
    _detailsScope.dispose();
    _timer?.cancel();
    _api?.close();
    _server.dispose();
    super.dispose();
  }

  LiveApi _createApi(String server) =>
      widget.apiFactory?.call(server) ?? LiveApi(server);

  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
    _active = state == AppLifecycleState.resumed;
    _timer?.cancel();
    if (_active && !_busy && _ready && (_pairing != null || _device != null)) {
      _retry();
    }
  }

  Future<void> _restore() async {
    if (_browser) {
      _api?.close();
      final api = _api = _createApi(widget.browserOrigin!);
      final session = await api.browserSession();
      if (!mounted) return;
      _ready = true;
      _device = session;
      await _sync();
      return;
    }
    final saved = await Device.load();
    if (!mounted) return;
    _ready = true;
    if (saved == null) return;
    _device = saved;
    _server.text = saved.origin.origin;
    _api = _createApi(_server.text);
    await _sync();
  }

  void _retry() {
    if (ModalRoute.of(context)?.isCurrent == false) {
      _timer = Timer(const Duration(seconds: 5), _retry);
      return;
    }
    if (!_ready || (_browser && _device == null)) {
      _run(_restore);
    } else if (_pairing != null) {
      _run(_poll);
    } else if (_device != null) {
      _run(_sync);
    } else {
      _run(_start);
    }
  }

  Future<void> _run(Future<void> Function() action) async {
    if (_busy || !mounted) return;
    _timer?.cancel();
    setState(() {
      _busy = true;
      _error = null;
    });
    try {
      await action();
    } on LiveError catch (e) {
      _error = e.message;
      if (e.status == 410 || (e.status == 403 && _pairing != null)) {
        _pairing = null;
      }
      if (e.status == 401 && _browser) {
        _clear();
        _ready = true;
      } else if (e.status == 401 && _device != null) {
        _clear();
        try {
          await Device.forget();
        } catch (_) {
          _ready = false;
        }
      }
      if (e.status == 409 && _device != null) {
        try {
          await _sync();
          _error =
              'Another edit was saved first. Review the updated application.';
        } catch (_) {}
      }
    } catch (_) {
      _error = !_ready && !_browser
          ? 'Cannot access secure storage. Unlock this device and retry.'
          : 'Could not sync. Check your connection and try again.';
    } finally {
      if (mounted) {
        setState(() {
          _busy = false;
        });
        if (_active && _error == null) {
          if (_pairing != null) {
            _timer = Timer(_pairing!.interval, _retry);
          } else if (_device != null) {
            _timer = Timer(const Duration(minutes: 1), _retry);
          }
        }
      }
    }
  }

  bool get _documentsEnabled => _capabilities['documents.read'] == true;
  // The fixed session contract includes device writability in this flag.
  // documents.read is an independent read gate, never a writability signal.
  bool get _regenerationEnabled =>
      _capabilities['documents.regenerateUnit'] == true;

  void _clear() {
    _invalidateArchive();
    _invalidateBasePreview();
    _device = null;
    _pairing = null;
    _profile = null;
    _pendingSelection = null;
    _profiles = {};
    _items = [];
    _positionKeys.clear();
    _positions = null;
    _after = null;
    _saved = false;
    _dashboard = null;
    _inbox = null;
    if (!_proofRoom) _section = _Section.track;
    _capabilities = {};
    _lastDraft = null;
    _retryKey = null;
    _api?.close();
    _api = null;
    _refreshDetailsScope();
  }

  Future<void> _start() async {
    _api?.close();
    _api = _createApi(_server.text);
    _pairing = await _api!.start();
  }

  Future<void> _poll() async {
    final api = _api!;
    final pairing = _pairing!;
    if (!DateTime.now().isBefore(pairing.expires)) {
      throw const LiveError('Code expired. Request another code.', 410);
    }
    final device = await api.poll(pairing);
    if (device == null) return;
    _pairing = null;
    try {
      await device.save();
    } catch (_) {
      try {
        await api.revoke(device);
      } catch (_) {}
      throw const LiveError(
        'Could not save this connection securely. Check tokens in web Settings before pairing again.',
      );
    }
    if (!mounted) return;
    _device = device;
    await _sync();
  }

  Future<void> _sync({String? selected}) async {
    final api = _api!, device = _device!;
    final session = await api.session(device);
    final profiles = await api.profiles(device);
    if (profiles.isEmpty) {
      throw const LiveError('Create a profile in Vitae, then refresh.');
    }
    final capabilities = session['capabilities'] as Json;
    final remember = capabilities['profiles.manage.read'] == true;
    String? requested = selected ?? _pendingSelection ?? _profile;
    if (requested == null && remember) {
      try {
        requested = await device.selectedProfile();
      } catch (_) {
        // A missing local preference must not prevent access to the account.
      }
    }
    final profile = profiles.containsKey(requested)
        ? requested!
        : profiles.keys.first;
    final items = await api.applications(device, profile);
    final after = _profile == profile ? _after : null;
    final positions =
        _section == _Section.find && capabilities['positions.read'] == true
        ? await api.positions(device, profile, saved: _saved, after: after)
        : null;
    final dashboard =
        _section == _Section.today && capabilities['dashboard.read'] == true
        ? await api.dashboard(device, profile)
        : null;
    List<InboxHeader>? inbox;
    if ((_section == _Section.inbox || dashboard != null) &&
        capabilities['inbox.read'] == true &&
        capabilities['gmail.read'] == true) {
      try {
        inbox = await api.inbox(device, profile);
      } on LiveError catch (e) {
        if (e.status == 401 || _section == _Section.inbox) rethrow;
        _error = 'Could not check waiting replies. Refresh to try again.';
      }
    }
    if (!mounted) return;
    _after = after;
    _positions = positions;
    _inbox = inbox;
    if (dashboard != null && inbox != null) {
      final open = {
        for (final item in items)
          if (const {
            DossierStage.sent,
            DossierStage.screening,
            DossierStage.interview,
            DossierStage.offer,
          }.contains(item.stage))
            item.id,
      };
      final waiting = inbox
          .map((row) => row.applicationId)
          .where(open.contains)
          .toSet();
      dashboard.priorities.removeWhere((entry) => waiting.contains(entry.id));
      dashboard.priorities.insertAll(0, [
        for (final id in waiting)
          (id: id, reason: 'Review a waiting reply', due: null),
      ]);
    }
    _dashboard = dashboard;
    final saveSelection =
        remember && (_profile != profile || _pendingSelection != null);
    if (_profile != profile || capabilities['pdf.archive'] != true) {
      _invalidateArchive();
    }
    if (_profile != profile || capabilities['pdf.base'] != true) {
      _invalidateBasePreview();
    }
    _profiles = profiles;
    _profile = profile;
    _pendingSelection = null;
    _capabilities = capabilities;
    if (!_sections.contains(_section)) _section = _Section.track;
    _items = items;
    _refreshDetailsScope();
    if (saveSelection) {
      try {
        await device.rememberProfile(profile);
      } catch (_) {
        _error ??= 'Could not remember this profile on this device.';
      }
    }
  }

  Future<void> _disconnect() async {
    final confirm = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: Text(_browser ? 'Sign out of Vitae?' : 'Disconnect this phone?'),
        content: Text(
          _browser
              ? 'This ends the session in all tabs of this browser.'
              : 'Revoke this device’s token and remove its saved connection. Your applications stay on the server.',
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(ctx),
            child: const Text('Cancel'),
          ),
          TextButton(
            onPressed: () => Navigator.pop(ctx, true),
            child: Text(_browser ? 'Sign out' : 'Disconnect'),
          ),
        ],
      ),
    );
    if (confirm != true || !mounted || _device == null) return;
    await _run(() async {
      await _api!.revoke(_device!);
      if (!_browser) await Device.forget();
      _clear();
    });
  }

  void _replace(ApplicationItem item) {
    _items = [item, ..._items.where((row) => row.id != item.id)];
  }

  Future<void> _reviewDrafts() async {
    if (_busy || _capabilities['agentDrafts.read'] != true) return;
    final profile = _profile!;
    final device = _device!;
    final api = _api!;
    await showDialog<void>(
      context: context,
      barrierDismissible: false,
      builder: (_) => AgentReview(
        api: api,
        device: device,
        profile: profile,
        profileName: _profiles[profile]!,
        writable: _capabilities['agentDrafts.decide'] == true,
        webReview: _capabilities['agentDrafts.web'] != false,
        inspect: _capabilities['agentDrafts.documents'] == true,
        prepare: _capabilities['agentDrafts.prepare'] == true,
      ),
    );
    if (mounted && identical(device, _device) && profile == _profile) {
      await _run(_sync);
    }
  }

  Future<void> _newDraft() async {
    final profile = _profile!;
    final device = _device!;
    final canTrack = _capabilities['workspace.applications.change'] == true;
    final draft = await showDialog<(String, String)>(
      context: context,
      builder: (_) => _DraftDialog(canTrack: canTrack),
    );
    if (!mounted || draft == null || profile != _profile || _device != device) {
      return;
    }
    if (canTrack && draft == ('', '')) {
      final saved = await Navigator.push<bool>(
        context,
        MaterialPageRoute(
          builder: (_) => WorkspaceTracking(
            api: _api!,
            device: device,
            profile: profile,
            capabilities: _capabilities,
            subject: _profiles[profile]!,
          ),
        ),
      );
      if (saved == true &&
          mounted &&
          _device == device &&
          _profile == profile) {
        await _run(_sync);
      }
      return;
    }
    final payload = (profile, draft.$1, draft.$2);
    if (_lastDraft != payload) {
      _lastDraft = payload;
      _retryKey = draftKey();
    }
    await _run(() async {
      _replace(
        await _api!.create(_device!, profile, draft.$1, draft.$2, _retryKey!),
      );
      _lastDraft = null;
      _retryKey = null;
      if (_section == _Section.today) await _sync();
      if (mounted) {
        ScaffoldMessenger.of(
          context,
        ).showSnackBar(const SnackBar(content: Text('Draft saved to Vitae')));
      }
    });
  }

  _LiveDetailsScope? _scopeFor(ApplicationItem item) {
    final api = _api;
    final device = _device;
    final profile = _profile;
    if (api == null || device == null || profile == null) return null;
    return _LiveDetailsScope(
      api: api,
      device: device,
      profile: profile,
      application: item,
      documentsEnabled: _documentsEnabled,
      activity: _capabilities['activity.read'] == true,
      changeActivity: _capabilities['activity.change'] == true,
      deleteNote: _capabilities['activity.deleteNote'] == true,
      tickPrep: _capabilities['activity.tickPrep'] == true,
      prepare:
          item.stage == DossierStage.interview &&
          _capabilities['activity.prepare'] == true,
      prepareStatus: _capabilities['activity.prepareStatus'] == true,
      checkRequirements: _capabilities['activity.checkRequirements'] == true,
      requirementsStatus: _capabilities['activity.requirementsStatus'] == true,
      editDetails:
          _capabilities['applications.edit'] == true && item.revision != null,
      generate: _capabilities['documents.generate'] == true,
      documentAIStatusEnabled: _capabilities['documents.aiStatus'] != false,
      documentAILookup: _capabilities['documents.aiLookup'] == true,
      pdf: _capabilities['pdf.export'] == true,
      styles: _capabilities['pdf.styles'] == true,
      appearance:
          item.stage == DossierStage.draft &&
          item.sentAt == null &&
          _capabilities['documents.appearance.read'] == true,
      changeAppearance: _capabilities['documents.appearance.change'] == true,
      sentCopy:
          item.sentAt != null &&
          _capabilities['documents.sentCopy.edit'] == true,
      sections:
          item.stage == DossierStage.draft &&
          item.sentAt == null &&
          _capabilities['documents.sections.read'] == true,
      changeSections: item.sentAt != null
          ? _capabilities['documents.sentCopy.sections'] == true
          : _capabilities['documents.sections.change'] == true,
      addSection: _capabilities['documents.sections.add'] == true,
      createSection: item.sentAt != null
          ? _capabilities['documents.sentCopy.createSection'] == true
          : _capabilities['documents.sections.create'] == true,
      addItem: item.sentAt != null
          ? _capabilities['documents.sentCopy.addItem'] == true
          : _capabilities['documents.sections.addItem'] == true,
      entries: item.sentAt != null
          ? (
              add: _capabilities['documents.sentCopy.addEntry'] == true,
              header: _capabilities['documents.sentCopy.edit'] == true,
              edit: _capabilities['documents.sentCopy.edit'] == true,
              skills: _capabilities['documents.sentCopy.entrySkills'] == true,
              sync: _capabilities['documents.sentCopy.syncProfile'] == true,
              combined:
                  _capabilities['documents.sentCopy.editEntryWithSkills'] ==
                  true,
              pull: _capabilities['documents.sentCopy.pullEntry'] == true,
              push: _capabilities['documents.sentCopy.pushEntry'] == true,
            )
          : (
              add: _capabilities['documents.sections.addEntry'] == true,
              header: _capabilities['documents.sections.header'] == true,
              edit: _capabilities['documents.sections.editEntry'] == true,
              skills: _capabilities['documents.sections.entrySkills'] == true,
              sync: _capabilities['documents.sections.syncProfile'] == true,
              combined:
                  _capabilities['documents.sections.editEntryWithSkills'] ==
                  true,
              pull: _capabilities['documents.sections.pullEntry'] == true,
              push: _capabilities['documents.sections.pushEntry'] == true,
            ),
      parts:
          item.stage == DossierStage.draft &&
          item.sentAt == null &&
          _capabilities['documents.parts'] == true,
      undoRewrite: !kIsWeb && _capabilities['documents.undoRewrite'] == true,
      undoEmailRewrite:
          item.stage == DossierStage.draft &&
          item.sentAt == null &&
          _capabilities['documents.undoEmailRewrite'] == true,
      restoreGroup: _capabilities['documents.restoreGroup'] == true,
      chat: _capabilities['documents.chat'] == true,
      ask: _capabilities['documents.ask'] == true,
      refineSet:
          item.stage == DossierStage.draft &&
          item.sentAt == null &&
          _capabilities['documents.refineSet'] == true,
      refineSetStatus: _capabilities['documents.refineSetStatus'] == true,
      postingReply: _capabilities['documents.postingReply'] == true,
      messageDraft: _capabilities['applications.messageDraft.read'] == true,
      writeMessage: _capabilities['applications.messageDraft.write'] == true,
      messageStatus: _capabilities['applications.messageDraft.status'] == true,
      changeMessageDraft:
          _capabilities['applications.messageDraft.change'] == true,
      undoMessage: _capabilities['documents.undoMessage'] == true,
      gmail: _capabilities['gmail.read'] == true,
      webApplication: _capabilities['applications.web'] != false,
      drafts: _capabilities['gmail.drafts'] == true,
      reply: _capabilities['gmail.reply'] == true,
      mailStatus: _capabilities['gmail.status'] == true,
      delivery: _capabilities['gmail.delivery'] == true,
      calendar: _capabilities['calendar.read'] == true,
      schedule: _capabilities['calendar.create'] == true,
      interviewDate:
          _capabilities['applications.interviewDate'] == true &&
          item.stage == DossierStage.interview &&
          item.revision != null,
      changeInterview: _capabilities['calendar.change'] == true,
      refine: _capabilities['documents.refine'] == true,
      refineUnit: _capabilities['documents.refineUnit'] == true,
      refineEmail:
          item.stage == DossierStage.draft &&
          item.sentAt == null &&
          _capabilities['documents.refineEmail'] == true,
      emailAIStatus: _capabilities['documents.emailAIStatus'] == true,
      writeEmail:
          item.stage == DossierStage.draft &&
          item.sentAt == null &&
          _capabilities['documents.writeEmail'] == true,
      emailWritingStatus: _capabilities['documents.emailWritingStatus'] == true,
      writeRevision: _capabilities['documents.change'] == true
          ? item.revision
          : null,
      regenerationEnabled: _regenerationEnabled,
      regenerationStatusEnabled:
          _capabilities['documents.regenerationStatus'] != false,
    );
  }

  void _refreshDetailsScope() {
    if (!mounted) return;
    final open = _detailsScope.value;
    if (open == null) return;
    ApplicationItem? application;
    for (final item in _items) {
      if (item.id == open.application.id) {
        application = item;
        break;
      }
    }
    if (application == null || open.profile != _profile) {
      _detailsScope.value = null;
      return;
    }
    final next = _scopeFor(application);
    if (next == null) {
      _detailsScope.value = null;
      return;
    }
    if (identical(open.api, next.api) &&
        identical(open.device, next.device) &&
        open.profile == next.profile &&
        open.application.id == next.application.id &&
        open.documentsEnabled == next.documentsEnabled &&
        open.activity == next.activity &&
        open.changeActivity == next.changeActivity &&
        open.deleteNote == next.deleteNote &&
        open.tickPrep == next.tickPrep &&
        open.prepare == next.prepare &&
        open.prepareStatus == next.prepareStatus &&
        open.checkRequirements == next.checkRequirements &&
        open.requirementsStatus == next.requirementsStatus &&
        open.editDetails == next.editDetails &&
        ((!next.activity && !next.editDetails) ||
            open.application.revision == next.application.revision) &&
        open.writeRevision == next.writeRevision &&
        open.generate == next.generate &&
        open.documentAIStatusEnabled == next.documentAIStatusEnabled &&
        open.documentAILookup == next.documentAILookup &&
        open.pdf == next.pdf &&
        open.styles == next.styles &&
        open.appearance == next.appearance &&
        open.changeAppearance == next.changeAppearance &&
        open.sections == next.sections &&
        open.sentCopy == next.sentCopy &&
        open.changeSections == next.changeSections &&
        open.addSection == next.addSection &&
        open.createSection == next.createSection &&
        open.addItem == next.addItem &&
        open.entries == next.entries &&
        open.parts == next.parts &&
        open.undoRewrite == next.undoRewrite &&
        open.undoEmailRewrite == next.undoEmailRewrite &&
        open.restoreGroup == next.restoreGroup &&
        open.chat == next.chat &&
        open.ask == next.ask &&
        open.refineSet == next.refineSet &&
        open.refineSetStatus == next.refineSetStatus &&
        open.postingReply == next.postingReply &&
        open.messageDraft == next.messageDraft &&
        open.writeMessage == next.writeMessage &&
        open.messageStatus == next.messageStatus &&
        open.changeMessageDraft == next.changeMessageDraft &&
        open.undoMessage == next.undoMessage &&
        (!(next.appearance ||
                next.sections ||
                next.ask ||
                next.refineSet ||
                next.postingReply ||
                next.messageDraft ||
                next.generate ||
                next.refine) ||
            open.application.revision == next.application.revision) &&
        open.gmail == next.gmail &&
        open.webApplication == next.webApplication &&
        open.drafts == next.drafts &&
        open.reply == next.reply &&
        open.mailStatus == next.mailStatus &&
        open.delivery == next.delivery &&
        ((!next.reply && !next.pdf && !next.delivery) ||
            open.application.revision == next.application.revision) &&
        open.calendar == next.calendar &&
        open.schedule == next.schedule &&
        open.interviewDate == next.interviewDate &&
        open.changeInterview == next.changeInterview &&
        ((!next.schedule && !next.changeInterview && !next.interviewDate) ||
            open.application.revision == next.application.revision) &&
        open.refine == next.refine &&
        open.refineUnit == next.refineUnit &&
        open.refineEmail == next.refineEmail &&
        open.emailAIStatus == next.emailAIStatus &&
        open.writeEmail == next.writeEmail &&
        open.emailWritingStatus == next.emailWritingStatus &&
        open.regenerationStatusEnabled == next.regenerationStatusEnabled &&
        open.regenerationEnabled == next.regenerationEnabled) {
      return;
    }
    _detailsScope.value = next;
  }

  void _details(ApplicationItem item) {
    final proof = _proofRoom;
    final scope = _scopeFor(item);
    if (scope == null) return;
    final generation = ++_detailsGeneration;
    _detailsScope.value = scope;
    unawaited(
      showDialog<void>(
        context: context,
        barrierDismissible: !proof,
        builder: (ctx) => ValueListenableBuilder<_LiveDetailsScope?>(
          valueListenable: _detailsScope,
          builder: (ctx, current, _) {
            if (current == null || generation != _detailsGeneration) {
              return _detailsChangedDialog(ctx);
            }
            if (!proof) return _detailsDialog(ctx, current, generation);
            final selected = current.application;
            return Scaffold(
              appBar: AppBar(
                leading: Tooltip(
                  message: 'Close documents',
                  excludeFromSemantics: true,
                  child: IconButton(
                    icon: const Icon(
                      Icons.close,
                      semanticLabel: 'Close documents',
                    ),
                    onPressed: () => Navigator.maybePop(ctx),
                  ),
                ),
                title: const Text('Proof Room'),
              ),
              body: SingleChildScrollView(
                padding: const EdgeInsets.all(20),
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(
                      selected.company,
                      style: Theme.of(ctx).textTheme.headlineSmall,
                    ),
                    Text(selected.role),
                    const SizedBox(height: 18),
                    _documents(current, generation, proof: true),
                  ],
                ),
              ),
            );
          },
        ),
      ).whenComplete(() {
        if (!mounted || generation != _detailsGeneration) return;
        _detailsGeneration += 1;
        _detailsScope.value = null;
        if (_section == _Section.inbox || _section == _Section.today) {
          unawaited(_run(_sync));
        }
      }),
    );
  }

  Widget _detailsChangedDialog(BuildContext context) => AlertDialog(
    title: const Text('Live view changed'),
    content: const Text(
      'The application or connection changed. Close this view and reopen it from the updated application list.',
    ),
    actions: [
      TextButton(
        onPressed: () => Navigator.pop(context),
        child: const Text('Close'),
      ),
    ],
  );

  Widget _documents(
    _LiveDetailsScope scope,
    int generation, {
    bool proof = false,
  }) {
    final item = scope.application;
    return LiveDocumentsView(
      key: ValueKey((
        scope.api,
        scope.device,
        scope.profile,
        item.id,
        scope.documentsEnabled,
        scope.regenerationEnabled,
        scope.regenerationStatusEnabled,
        scope.documentAIStatusEnabled,
      )),
      api: scope.api,
      device: scope.device,
      profile: scope.profile,
      applicationId: item.id,
      enabled: scope.documentsEnabled,
      writeRevision: scope.writeRevision,
      parts: scope.parts,
      undoRewrite: scope.undoRewrite,
      undoEmailRewrite: scope.undoEmailRewrite,
      restoreGroup: scope.restoreGroup,
      chat: scope.chat,
      askRevision: scope.ask ? item.revision : null,
      refineSetRevision: scope.refineSet ? item.revision : null,
      refineSetStatus: scope.refineSetStatus,
      postingRevision: scope.postingReply ? item.revision : null,
      undoMessage: scope.undoMessage,
      generateRevision: scope.generate ? item.revision : null,
      pdf: scope.pdf,
      styles: proof && scope.styles,
      appearance: scope.appearance,
      changeAppearance: scope.changeAppearance,
      sections: scope.sections,
      sentCopy: scope.sentCopy,
      changeSections: scope.changeSections,
      addSection: scope.addSection,
      createSection: scope.createSection,
      addItem: scope.addItem,
      entries: scope.entries,
      draftName: item.company,
      gmail: !proof && scope.gmail,
      calendar: !proof && scope.calendar,
      refineRevision: scope.refine ? item.revision : null,
      refineUnit: scope.refineUnit,
      refineEmail: scope.refineEmail,
      emailAIStatus: scope.emailAIStatus,
      writeEmail: scope.writeEmail,
      emailWritingStatus: scope.emailWritingStatus,
      onRestore: () => unawaited(_run(_sync)),
      regenerationEnabled: scope.regenerationEnabled,
      regenerationStatusEnabled: scope.regenerationStatusEnabled,
      documentAIStatusEnabled: scope.documentAIStatusEnabled,
      documentAILookup: scope.documentAILookup,
      regenerationStore: _regenerationStore,
      isScopeCurrent: () =>
          mounted &&
          generation == _detailsGeneration &&
          identical(_detailsScope.value, scope),
    );
  }

  Widget _detailsDialog(
    BuildContext context,
    _LiveDetailsScope scope,
    int generation,
  ) {
    final item = scope.application;
    final api = scope.api;
    final device = scope.device;
    final profile = scope.profile;
    Future<void> openWeb({String? tab}) async {
      if (!mounted ||
          generation != _detailsGeneration ||
          !identical(_detailsScope.value, scope)) {
        return;
      }
      // Use the browser's own session. No device credentials or mail content
      // are included in the URL, and no write is triggered by this link.
      final uri = device.origin.replace(
        pathSegments: ['applications', item.id],
        queryParameters: tab == null ? null : {'tab': tab},
      );
      try {
        if (await launchUrl(uri, mode: LaunchMode.externalApplication)) return;
      } catch (_) {
        // The browser may be unavailable on this platform.
      }
      if (context.mounted) {
        ScaffoldMessenger.of(context).showSnackBar(
          const SnackBar(content: Text('Could not open Vitae in the browser.')),
        );
      }
    }

    return AlertDialog(
      title: Text(item.company.isEmpty ? item.role : item.company),
      content: SingleChildScrollView(
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            SelectableText(
              [
                if (item.company.isNotEmpty) item.role,
                item.stage.label,
                item.location,
                item.mode,
                item.salary,
                item.postingUrl,
                if (item.deadline != null)
                  'Due ${formatLongDate(item.deadline!)}',
                if (item.interviewAt != null)
                  'Interview ${formatLongDate(item.interviewAt!)} · ${formatClock(item.interviewAt!)}',
                if (item.sentAt == null)
                  scope.webApplication
                      ? 'Mark it as sent from the stage menu, or send it from the web app.'
                      : 'Mark it as sent from the stage menu.',
              ].where((text) => text.isNotEmpty).join('\n'),
            ),
            if (_capabilities['workspace.facts.read'] == true)
              TextButton.icon(
                icon: const Icon(Icons.fact_check_outlined),
                label: const Text('Application facts'),
                onPressed: () {
                  if (!identical(_detailsScope.value, scope)) return;
                  Navigator.push<void>(
                    context,
                    MaterialPageRoute(
                      builder: (_) => WorkspaceScreen(
                        api: scope.api,
                        device: scope.device,
                        profile: scope.profile,
                        area: 'facts',
                        application: item.id,
                        subject: '${item.role} · ${item.company}',
                        capabilities: _capabilities,
                      ),
                    ),
                  );
                },
              ),
            if (scope.editDetails)
              TextButton.icon(
                icon: const Icon(Icons.edit_outlined),
                label: const Text('Edit details'),
                onPressed: () async {
                  final refresh = await showDialog<bool>(
                    context: context,
                    barrierDismissible: false,
                    builder: (ctx) =>
                        ValueListenableBuilder<_LiveDetailsScope?>(
                          valueListenable: _detailsScope,
                          builder: (ctx, current, _) {
                            if (generation != _detailsGeneration ||
                                current == null ||
                                !identical(current.device, device) ||
                                current.profile != profile ||
                                current.application.id != item.id) {
                              return _detailsChangedDialog(ctx);
                            }
                            return LiveDetailsEditor(
                              item: item,
                              current:
                                  current.editDetails &&
                                  current.application.revision == item.revision,
                              save: (changes, key) => api.editDetails(
                                device,
                                profile,
                                item,
                                changes,
                                key,
                              ),
                            );
                          },
                        ),
                  );
                  if (refresh != true ||
                      !mounted ||
                      !context.mounted ||
                      generation != _detailsGeneration) {
                    return;
                  }
                  Navigator.pop(context);
                  if (_section != _Section.today &&
                      _section != _Section.inbox) {
                    await _run(_sync);
                  }
                },
              ),
            if (scope.activity)
              TextButton.icon(
                icon: const Icon(Icons.history),
                label: Text(
                  item.stage == DossierStage.offer
                      ? 'Offer, notes and history'
                      : 'Notes, interviews and history',
                ),
                onPressed: () => showDialog<void>(
                  context: context,
                  barrierDismissible: false,
                  builder: (ctx) => ValueListenableBuilder<_LiveDetailsScope?>(
                    valueListenable: _detailsScope,
                    builder: (ctx, current, _) =>
                        generation != _detailsGeneration ||
                            !identical(scope, current)
                        ? _detailsChangedDialog(ctx)
                        : LiveActivity(
                            api: api,
                            device: device,
                            profile: profile,
                            app: item.id,
                            canChange: scope.changeActivity,
                            canDeleteNote: scope.deleteNote,
                            canTickPrep: scope.tickPrep,
                            prepare: scope.prepare,
                            prepareStatus: scope.prepareStatus,
                            checkRequirements: scope.checkRequirements,
                            requirementsStatus: scope.requirementsStatus,
                            attempts: _regenerationStore,
                          ),
                  ),
                ),
              ),
            if (scope.messageDraft)
              TextButton.icon(
                icon: const Icon(Icons.drafts_outlined),
                label: const Text('Saved message'),
                onPressed: () async {
                  bool current() =>
                      mounted &&
                      generation == _detailsGeneration &&
                      identical(_detailsScope.value, scope);
                  if (!current()) return;
                  final result = await showDialog<String>(
                    context: context,
                    barrierDismissible: false,
                    builder: (ctx) =>
                        ValueListenableBuilder<_LiveDetailsScope?>(
                          valueListenable: _detailsScope,
                          builder: (ctx, _, _) => !current()
                              ? _detailsChangedDialog(ctx)
                              : MessageDraftDialog(
                                  api: api,
                                  device: device,
                                  profile: profile,
                                  app: item.id,
                                  writable: scope.changeMessageDraft,
                                  status: scope.messageStatus,
                                  revision: scope.writeMessage
                                      ? item.revision
                                      : null,
                                  kinds: switch (item.stage) {
                                    DossierStage.sent ||
                                    DossierStage.screening => const [
                                      'follow-up',
                                    ],
                                    DossierStage.offer => const [
                                      'accept',
                                      'more',
                                      'decline',
                                    ],
                                    _ => const [],
                                  },
                                  attempts: _regenerationStore,
                                  current: current,
                                ),
                        ),
                  );
                  if (result == null || !context.mounted || !current()) return;
                  ScaffoldMessenger.of(
                    context,
                  ).showSnackBar(SnackBar(content: Text(result)));
                  await _run(_sync);
                },
              ),
            if ((scope.delivery || scope.mailStatus) && scope.gmail)
              ApplicationDelivery(
                canSend: scope.delivery,
                key: ObjectKey(scope),
                api: api,
                device: device,
                profile: profile,
                application: item.id,
                initial: item.stage == DossierStage.draft,
                current: () =>
                    mounted &&
                    generation == _detailsGeneration &&
                    identical(_detailsScope.value, scope),
                refresh: () async {
                  if (!context.mounted) return;
                  Navigator.pop(context);
                  if (_section != _Section.today &&
                      _section != _Section.inbox) {
                    await _run(_sync);
                  }
                },
              ),
            if (scope.interviewDate)
              ScheduleInterviewButton(
                key: ValueKey(('local', item.id, item.revision)),
                localOnly: true,
                previous: item.interviewAt,
                api: api,
                device: device,
                profile: profile,
                application: item.id,
                revision: item.revision!,
                current: () =>
                    mounted &&
                    generation == _detailsGeneration &&
                    identical(_detailsScope.value, scope),
                refresh: () => unawaited(_run(_sync)),
              ),
            if (scope.gmail || scope.calendar)
              Wrap(
                children: [
                  if (scope.drafts || scope.mailStatus)
                    ReplyEditorButton(
                      canDraft: scope.drafts,
                      canCheck: scope.mailStatus,
                      canSend: scope.reply,
                      api: api,
                      device: device,
                      profile: profile,
                      application: item.id,
                      current: () =>
                          mounted &&
                          generation == _detailsGeneration &&
                          identical(_detailsScope.value, scope),
                    ),
                  if (scope.drafts && scope.webApplication)
                    TextButton.icon(
                      onPressed: () => openWeb(tab: 'conversation'),
                      icon: const Icon(Icons.open_in_new),
                      label: const Text('Review replies on the web'),
                    ),
                  if (scope.gmail && scope.webApplication)
                    TextButton.icon(
                      onPressed: () => openWeb(tab: 'email'),
                      icon: const Icon(Icons.open_in_new),
                      label: const Text('Review email on the web'),
                    ),
                  if (scope.calendar &&
                      item.revision != null &&
                      (item.interviewAt == null
                          ? scope.schedule
                          : scope.changeInterview &&
                                item.interviewAt!.isAfter(DateTime.now())))
                    ScheduleInterviewButton(
                      key: ValueKey('${item.id}:${item.revision}'),
                      previous: item.interviewAt,
                      api: api,
                      device: device,
                      profile: profile,
                      application: item.id,
                      revision: item.revision!,
                      current: () =>
                          mounted &&
                          generation == _detailsGeneration &&
                          identical(_detailsScope.value, scope),
                      refresh: () => unawaited(_run(_sync)),
                    ),
                  if (scope.calendar && scope.webApplication)
                    TextButton.icon(
                      onPressed: () => openWeb(),
                      icon: const Icon(Icons.open_in_new),
                      label: const Text('Manage interviews on the web'),
                    ),
                ],
              ),
            const SizedBox(height: 18),
            _documents(scope, generation),
          ],
        ),
      ),
      actions: [
        TextButton(
          onPressed: () => Navigator.maybePop(context),
          child: const Text('Close'),
        ),
      ],
    );
  }

  bool _currentPosition(Position job, {bool unsaving = false}) =>
      _section == _Section.find &&
      _positions?.items.contains(job) == true &&
      _capabilities['positions.change'] == true &&
      (!unsaving || _saved && _capabilities['positions.unsave'] == true);

  Future<void> _startPosition(Position job) async {
    if (_busy || !_currentPosition(job)) return;
    final profile = _profile!;
    final webApplication = _capabilities['applications.web'] != false;
    final approved = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: const Text('Create a tracked draft?'),
        scrollable: true,
        content: Text(
          '${job.title} · ${job.company}\n${_profiles[profile]}\n\nDossier will link the posting to this profile. Nothing will be sent.'
          '${job.complete
              ? ''
              : webApplication
              ? '\n\nThe saved text may be incomplete. Review it in the browser to fetch or edit the text and check the selected profile before creating an application.'
              : '\n\nThe saved text may be incomplete. Check the posting and selected profile before creating an application.'}',
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(ctx, false),
            child: const Text('Cancel'),
          ),
          if (webApplication)
            TextButton(
              onPressed: () async {
                if (_device == null ||
                    profile != _profile ||
                    !_currentPosition(job)) {
                  return;
                }
                final uri = _device!.origin.replace(
                  path: '/new',
                  queryParameters: {'posting': job.id},
                );
                Navigator.pop(ctx, false);
                try {
                  if (await launchUrl(
                    uri,
                    mode: LaunchMode.externalApplication,
                  )) {
                    return;
                  }
                } catch (_) {
                  // The same posting can still be opened from Positions.
                }
                if (mounted) {
                  ScaffoldMessenger.of(context).showSnackBar(
                    const SnackBar(
                      content: Text('Could not open Vitae in the browser.'),
                    ),
                  );
                }
              },
              child: const Text('Review in browser'),
            ),
          FilledButton(
            onPressed: () => Navigator.pop(ctx, true),
            child: const Text('Create draft'),
          ),
        ],
      ),
    );
    if (approved != true ||
        !mounted ||
        profile != _profile ||
        !_currentPosition(job)) {
      return;
    }
    await _run(() async {
      final key = (profile, job.id, job.revision);
      final created = await _api!.create(
        _device!,
        profile,
        job.company,
        job.title,
        _positionKeys.putIfAbsent(key, draftKey),
        position: job,
      );
      if (!mounted) return;
      _positionKeys.remove(key);
      _replace(created);
      _section = _Section.track;
      _positions = null;
      ScaffoldMessenger.of(context).removeCurrentSnackBar();
      ScaffoldMessenger.of(context).showSnackBar(
        const SnackBar(content: Text('Draft created from posting.')),
      );
    });
  }

  Future<void> _portalSearch() async {
    if (_busy || _section != _Section.find) return;
    final device = _device!, profile = _profile!, api = _api!;
    final canStart = _capabilities['positions.search'] == true;
    final receipts = SearchReceiptStore(device, profile);
    bool current() =>
        mounted &&
        identical(device, _device) &&
        identical(api, _api) &&
        profile == _profile &&
        _section == _Section.find &&
        _capabilities[canStart ? 'positions.search' : 'positions.status'] ==
            true;
    void notice(String text) {
      if (current()) {
        ScaffoldMessenger.of(
          context,
        ).showSnackBar(SnackBar(content: Text(text)));
      }
    }

    SearchReceipt? receipt;
    try {
      receipt = await receipts.latest();
    } catch (_) {
      notice('Could not read the last search. Check secure storage.');
      return;
    }
    if (!mounted || !current() || _busy) return;
    if (!canStart) {
      final handle = receipt?.key;
      if (handle == null) {
        notice('No search saved for this profile on this device.');
        return;
      }
      await _run(() async {
        final PortalResult result;
        try {
          result = await api.portalSearch(device, profile, handle, null);
          await receipts.confirm(handle, expected: receipt?.pending);
        } catch (e) {
          if (e is LiveError && e.status == 401) rethrow;
          notice(
            'Could not confirm the last search. Check the shared library.',
          );
          return;
        }
        notice(switch (result.status) {
          'DONE' => 'Search complete. ${result.found} new positions.',
          'FAILED' => 'The last search stopped before finishing.',
          _ => 'Search pending. Check again later.',
        });
        if (current() && result.status == 'DONE') await _sync();
      });
      return;
    }
    final pages = _capabilities['positions.searchMore'] == true;
    final previous = receipt;
    Future<void> confirm(String key) async {
      try {
        await receipts.confirm(key, expected: receipt?.pending);
      } catch (_) {
        throw const SearchReceiptNotUpdated();
      }
      receipt = (key: key, pending: null);
    }

    final refresh = await showDialog<bool>(
      context: context,
      barrierDismissible: false,
      builder: (_) => PortalSearch(
        previous: previous?.key,
        pending: previous?.pending,
        pages: pages,
        request: (key, query) async {
          if (!current()) throw const SearchNotStarted();
          if (query != null) {
            try {
              if (receipt?.key == key) {
                if (!pages || receipt?.pending == null) {
                  throw const SearchNotStarted();
                }
                await receipts.verifyPending(key, query);
              } else {
                await receipts.save(
                  key,
                  previous: receipt?.key,
                  pending: pages ? query : null,
                );
                receipt = (key: key, pending: pages ? query : null);
              }
            } catch (_) {
              throw const SearchNotStarted();
            }
          }
          if (!current() ||
              query != null &&
                  pages &&
                  _capabilities['positions.searchMore'] != true) {
            throw const SearchNotStarted();
          }
          final PortalResult result;
          try {
            result = await api.portalSearch(device, profile, key, query);
          } on LiveError catch (e) {
            if (query != null && [400, 409, 422].contains(e.status)) {
              await confirm(key);
            }
            rethrow;
          }
          if (receipt?.pending != null) {
            await confirm(key);
          }
          return result;
        },
      ),
    );
    if (current() && refresh == true) {
      _saved = false;
      _after = null;
      await _run(_sync);
    }
  }

  Widget _find() {
    final page = _positions;
    if (page == null) return const SizedBox.shrink();
    final status = _capabilities['positions.status'] == true;
    final canScore = _capabilities['positions.score'] == true;
    final canSearch = _capabilities['positions.search'] == true;
    return LivePositions(
      key: ValueKey((_profile, _after, _saved)),
      page: page,
      items: _items,
      busy: _busy,
      saved: _saved,
      open: _details,
      canChange: _capabilities['positions.change'] == true,
      canUnsave: _capabilities['positions.unsave'] == true,
      webApplication: _capabilities['applications.web'] != false,
      canStartScore: canScore,
      canStartSearch: canSearch,
      score: !canScore && !status
          ? null
          : (job, start) async {
              if (start && !canScore) return;
              final device = _device!, profile = _profile!, api = _api!;
              if (start) {
                final approved = await showDialog<bool>(
                  context: context,
                  builder: (ctx) => AlertDialog(
                    scrollable: true,
                    title: const Text('Score this position?'),
                    content: Text(
                      'Send ${job.title} at ${job.company} and the profile “${_profiles[profile]}” to the scoring service selected in Vitae settings? This may use paid credits.',
                    ),
                    actions: [
                      TextButton(
                        onPressed: () => Navigator.pop(ctx, false),
                        child: const Text('Cancel'),
                      ),
                      FilledButton(
                        onPressed: () => Navigator.pop(ctx, true),
                        child: const Text('Score now'),
                      ),
                    ],
                  ),
                );
                if (approved != true) return;
              }
              if (!mounted ||
                  !identical(_device, device) ||
                  profile != _profile ||
                  (start && _capabilities['positions.score'] != true) ||
                  !_currentPosition(job)) {
                return;
              }
              await _run(() async {
                String message;
                try {
                  message = await api.positionScore(
                    device,
                    profile,
                    job,
                    key: start ? draftKey() : null,
                  );
                } catch (e) {
                  message = e is LiveError && e.status == 404
                      ? 'No score request available for this device.'
                      : e is LiveError && e.status == 409
                      ? 'Check scoring settings, profile levels and any pending score.'
                      : 'Score unconfirmed. Check status before requesting another score.';
                }
                if (!mounted ||
                    !identical(_device, device) ||
                    profile != _profile) {
                  return;
                }
                ScaffoldMessenger.of(
                  context,
                ).showSnackBar(SnackBar(content: Text(message)));
                if (message.endsWith('% match')) await _sync();
              });
            },
      searchPortals: canSearch || status ? _portalSearch : null,
      start: _startPosition,
      load: (saved, after) => _run(() async {
        final next = await _api!.positions(
          _device!,
          _profile!,
          saved: saved,
          after: after,
        );
        if (!mounted) return;
        _saved = saved;
        _after = after;
        _positions = next;
      }),
      save: (job) {
        if (!_currentPosition(job)) return;
        _run(() async {
          await _api!.savePosition(_device!, _profile!, job);
          if (!mounted) return;
          _positions = (
            items: page.items.where((row) => row.id != job.id).toList(),
            next: page.next,
          );
          ScaffoldMessenger.of(context).showSnackBar(
            const SnackBar(content: Text('Saved to your shared library.')),
          );
        });
      },
      unsave: (job) {
        if (!_currentPosition(job, unsaving: true)) return;
        final api = _api!;
        final device = _device!;
        final profile = _profile!;
        _run(() async {
          await api.unsavePosition(device, profile, job);
          if (!mounted ||
              !identical(api, _api) ||
              !identical(device, _device) ||
              profile != _profile ||
              !_currentPosition(job, unsaving: true)) {
            return;
          }
          final current = _positions!;
          _positions = (
            items: current.items.where((row) => row.id != job.id).toList(),
            next: current.next,
          );
          ScaffoldMessenger.of(context).showSnackBar(
            const SnackBar(content: Text('Removed from saved positions.')),
          );
        });
      },
    );
  }

  Widget _replyDesk() {
    final byId = {for (final item in _items) item.id: item};
    final messages = <String, InboxHeader>{};
    for (final row in _inbox ?? const <InboxHeader>[]) {
      if (byId.containsKey(row.applicationId)) {
        messages.putIfAbsent(row.applicationId, () => row);
      }
    }
    return ListView(
      key: ValueKey(_profile),
      padding: const EdgeInsets.fromLTRB(20, 12, 20, 30),
      children: [
        const SectionHeading(
          'Reply Desk',
          subtitle: 'Latest unanswered mail by application · up to 20 messages',
        ),
        if (_capabilities['inbox.manage'] == true)
          TextButton.icon(
            icon: const Icon(Icons.inbox_outlined),
            label: const Text('Manage saved mail'),
            onPressed: _busy
                ? null
                : () async {
                    final device = _device!, profile = _profile!, api = _api!;
                    await showDialog<void>(
                      context: context,
                      builder: (_) => SavedMail(
                        canMove: _capabilities['inbox.move'] == true,
                        api: api,
                        device: device,
                        profile: profile,
                        applications: _items,
                      ),
                    );
                    if (mounted &&
                        identical(device, _device) &&
                        profile == _profile) {
                      await _run(_sync);
                    }
                  },
          ),
        const SizedBox(height: 16),
        if (_inbox != null && messages.isEmpty)
          EmptyState(
            title: 'No linked replies waiting',
            message: _capabilities['inbox.manage'] == true
                ? 'Check unlinked messages in Manage saved mail.'
                : 'Unlinked mail requires access to Manage saved mail.',
            icon: Icons.mail_outline,
          ),
        for (final row in messages.values)
          Padding(
            padding: const EdgeInsets.only(bottom: 12),
            child: PaperCard(
              onTap: () => _details(byId[row.applicationId]!),
              semanticLabel:
                  'Open ${byId[row.applicationId]!.company} correspondence: ${row.subject}',
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Text(
                    '${formatShortDate(row.sentAt)} · ${formatClock(row.sentAt)}',
                    style: Theme.of(context).textTheme.bodySmall,
                  ),
                  const SizedBox(height: 6),
                  Text(
                    byId[row.applicationId]!.company,
                    style: Theme.of(context).textTheme.titleMedium,
                  ),
                  Text(byId[row.applicationId]!.role),
                  const SizedBox(height: 12),
                  Text(
                    row.subject.isEmpty ? '(No subject)' : row.subject,
                    maxLines: 3,
                    overflow: TextOverflow.ellipsis,
                  ),
                ],
              ),
            ),
          ),
      ],
    );
  }

  Widget _proofApplications() {
    if (!_documentsEnabled || _items.isEmpty) {
      return SingleChildScrollView(
        child: EmptyState(
          title: _documentsEnabled
              ? 'No applications yet'
              : 'Documents unavailable',
          message: _documentsEnabled
              ? 'Create an application or choose another profile.'
              : 'This server does not offer document reads. Use the web app to view documents.',
          icon: Icons.description_outlined,
        ),
      );
    }
    return ListView.builder(
      key: ValueKey(_profile),
      padding: const EdgeInsets.fromLTRB(20, 12, 20, 30),
      itemCount: _items.length + 1,
      itemBuilder: (context, index) {
        if (index == 0) {
          return const Padding(
            padding: EdgeInsets.only(bottom: 16),
            child: SectionHeading(
              'Proof Room',
              subtitle: 'Choose an application to review its documents.',
            ),
          );
        }
        final item = _items[index - 1];
        return Padding(
          padding: const EdgeInsets.only(bottom: 12),
          child: PaperCard(
            semanticLabel: 'Review documents for ${item.company}, ${item.role}',
            onTap: _busy ? null : () => _details(item),
            child: Row(
              children: [
                Expanded(
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      if (item.company.isNotEmpty)
                        Text(
                          item.company,
                          style: Theme.of(context).textTheme.titleMedium,
                        ),
                      Text(item.role),
                      const SizedBox(height: 8),
                      StageBadge(item.stage),
                    ],
                  ),
                ),
                const Icon(Icons.chevron_right),
              ],
            ),
          ),
        );
      },
    );
  }

  Widget _connect(BuildContext context) {
    if (_browser) {
      return Center(
        child: FilledButton(
          onPressed: () => launchUrl(
            Uri.parse(widget.browserOrigin!).resolve('/login'),
            webOnlyWindowName: '_self',
          ),
          child: const Text('Sign in to Vitae'),
        ),
      );
    }
    final pairing = _pairing;
    return ListView(
      padding: const EdgeInsets.all(22),
      children: [
        Text(
          pairing == null ? 'Connect to Vitae' : 'Approve this phone',
          style: Theme.of(context).textTheme.displaySmall,
        ),
        const SizedBox(height: 18),
        if (pairing == null) ...[
          const Text(
            'Enter the address you use to sign in. Demo applications stay on this phone.',
          ),
          const SizedBox(height: 18),
          TextField(
            controller: _server,
            keyboardType: TextInputType.url,
            autocorrect: false,
            enabled: !_busy,
            decoration: const InputDecoration(
              labelText: 'Vitae server URL',
              hintText: 'https://dossier.example.com',
            ),
          ),
          const SizedBox(height: 16),
          FilledButton(
            onPressed: _busy ? null : () => _run(_start),
            child: const Text('Get pairing code'),
          ),
        ] else ...[
          Text(
            'Sign in at ${_api!.origin.host} and enter this code. Return here to finish pairing.',
          ),
          const SizedBox(height: 20),
          PaperCard(
            child: Column(
              children: [
                Text(
                  pairing.code,
                  style: Theme.of(
                    context,
                  ).textTheme.displayMedium?.copyWith(letterSpacing: 5),
                ),
                Text('Expires at ${formatClock(pairing.expires.toLocal())}'),
              ],
            ),
          ),
          const SizedBox(height: 18),
          FilledButton(
            onPressed: () async {
              try {
                if (await launchUrl(
                  pairing.approval(_api!.origin),
                  mode: LaunchMode.externalApplication,
                )) {
                  return;
                }
              } catch (_) {}
              if (context.mounted) {
                ScaffoldMessenger.of(context).showSnackBar(
                  const SnackBar(
                    content: Text('Open the link below in your browser.'),
                  ),
                );
              }
            },
            child: const Text('Open Vitae in browser'),
          ),
          const SizedBox(height: 12),
          SelectableText(pairing.approval(_api!.origin).toString()),
          TextButton(
            onPressed: _busy
                ? null
                : () {
                    _timer?.cancel();
                    _clear();
                    setState(() => _error = null);
                  },
            child: const Text('Cancel pairing'),
          ),
        ],
      ],
    );
  }

  Future<void> _baseResume(String profile) async {
    final device = _device!, api = _api!;
    bool current() =>
        mounted &&
        identical(device, _device) &&
        identical(api, _api) &&
        _profile == profile &&
        _capabilities['pdf.base'] == true;
    BasePdf? download;
    await _run(() async {
      try {
        download = await api.baseResumePdf(device, profile);
        if (kIsWeb && current()) {
          final file = download!;
          await const PdfOutput().share(file.bytes, file.filename);
        }
      } catch (_) {
        if (mounted && current()) {
          ScaffoldMessenger.of(context).showSnackBar(
            const SnackBar(
              content: Text(
                'Could not export this résumé. Refresh the profile and try again.',
              ),
            ),
          );
        }
      }
    });
    final file = download;
    if (kIsWeb || !mounted || !current() || file == null) return;
    final invalidated = Completer<void>();
    _basePreview = invalidated;
    final canvas = DossierScope.of(context).palette.canvas;
    try {
      await showDialog<void>(
        context: context,
        useSafeArea: false,
        builder: (_) => PdfProof(
          bytes: file.bytes,
          title: 'Base résumé',
          filename: file.filename,
          shareOnPreviewFailure: true,
          output: const PdfOutput(),
          current: current,
          invalidated: invalidated.future,
          canvas: canvas,
        ),
      );
    } finally {
      if (identical(_basePreview, invalidated)) _invalidateBasePreview();
    }
  }

  Widget _profileMenu(String profile) {
    final api = _api!;
    final device = _device!;
    final name = _profiles[profile]!;
    final changeThemes = _capabilities['profile.themes.change'] == true;
    final customWrite = _capabilities['profile.customSections.change'] == true;
    final customFormat = _capabilities['profile.customSections.format'] == true;
    final changeSections =
        _capabilities['profile.resumeSections.change'] == true;
    final screens = <String, Widget>{
      'Appearance': const SettingsScreen(appearanceOnly: true),
      if (_browser && _capabilities['settings.notifications'] == true)
        'Notification preferences': NotificationPreferencesScreen(
          api: api,
          device: device,
          webhookKeys: _capabilities['settings.webhookKeys'] == true,
        ),
      if (_browser && _capabilities['settings.notificationChannels'] == true)
        'Notification channels': NotificationChannelsScreen(
          api: api,
          device: device,
          testSends: _capabilities['settings.notificationTests'] == true,
        ),
      if (_browser && _capabilities['settings.notificationLog'] == true)
        'Delivery log': NotificationLogScreen(api: api, device: device),
      if (_browser && _capabilities['settings.guidance'] == true)
        'Writing guidance': WritingGuidanceScreen(api: api, device: device),
      if (_browser && _capabilities['settings.writing'] == true)
        'Writing settings': WritingSettingsScreen(api: api, device: device),
      for (final area in workspaceLabels.entries)
        if (_capabilities['workspace.${area.key}.read'] == true)
          area.value: WorkspaceScreen(
            api: api,
            device: device,
            profile: profile,
            area: area.key,
            capabilities: _capabilities,
            subject: const {'applications', 'gap', 'jump'}.contains(area.key)
                ? name
                : '',
          ),
      if (_capabilities['profiles.manage.read'] == true)
        'Manage profiles': ProfileManagementScreen(
          api: api,
          device: device,
          profile: profile,
          writable: _capabilities['profiles.manage.change'] == true,
          deletion: _capabilities['profiles.manage.delete'] == true,
          translation: _capabilities['profiles.manage.translate'] == true,
          translationStatus:
              _capabilities['profiles.manage.translation_status'] == true,
        ),
      if (_capabilities['profile.basics.read'] == true)
        'Profile basics': ProfileBasicsScreen(
          api: api,
          device: device,
          profile: profile,
          name: name,
          writable: _capabilities['profile.basics.change'] == true,
        ),
      if (_capabilities['profile.resume.read'] == true)
        'Résumé settings': ResumeSettingsScreen(
          api: api,
          device: device,
          profile: profile,
          name: name,
          writable: _capabilities['profile.resume.change'] == true,
        ),
      if (_capabilities['profile.themes.read'] == true)
        'Résumé themes': ThemeLibraryScreen(
          key: ValueKey((device.origin, device.deviceId, profile)),
          api: api,
          device: device,
          profile: profile,
          name: name,
          writable: changeThemes,
          current: () =>
              mounted &&
              identical(device, _device) &&
              profile == _profile &&
              _capabilities['profile.themes.read'] == true &&
              (!changeThemes || _capabilities['profile.themes.change'] == true),
        ),
      if (_capabilities['profile.resumeSections.read'] == true)
        'Résumé sections': ResumeSectionsScreen(
          key: ValueKey((device.origin, device.deviceId, profile)),
          api: api,
          device: device,
          profile: profile,
          name: name,
          writable: changeSections,
          current: () =>
              mounted &&
              identical(device, _device) &&
              profile == _profile &&
              _capabilities['profile.resumeSections.read'] == true &&
              (!changeSections ||
                  _capabilities['profile.resumeSections.change'] == true),
        ),
      if (_capabilities['profile.target.read'] == true)
        'Job preferences': ProfileTargetScreen(
          api: api,
          device: device,
          profile: profile,
          name: name,
          writable: _capabilities['profile.target.change'] == true,
        ),
      if (_capabilities['profile.photo.read'] == true)
        'Resume photo': ProfilePhotoScreen(
          api: api,
          device: device,
          profile: profile,
          writable: _capabilities['profile.photo.change'] == true,
          canRestore: _capabilities['profile.photo.restore'] == true,
        ),
      if (_capabilities['profile.skills.read'] == true)
        'Skills': ProfileSkillsScreen(
          api: api,
          device: device,
          profile: profile,
          name: name,
          canOrder: _capabilities['profile.skills.order'] == true,
          canRenameGroup: _capabilities['profile.skills.renameGroup'] == true,
          writable: _capabilities['profile.skills.change'] == true,
        ),
      if (_capabilities['profile.askedSkills.read'] == true)
        'What employers ask for': AskedSkillsScreen(
          api: api,
          device: device,
          profile: profile,
          writable: _capabilities['profile.askedSkills.change'] == true,
        ),
      if (_capabilities['profile.experience.read'] == true)
        'Experience': ProfileExperienceScreen(
          api: api,
          device: device,
          profile: profile,
          writable: _capabilities['profile.experience.change'] == true,
          readOrder: _capabilities['profile.entryOrder.read'] == true,
          canOrder: _capabilities['profile.entryOrder.change'] == true,
          canManage: _capabilities['profile.experience.manage'] == true,
          canLinkSkills:
              _capabilities['profile.experience.linkSkills'] == true &&
              _capabilities['profile.skills.change'] == true,
        ),
      for (final section in EntrySection.values)
        if (_capabilities['profile.${section.name}.read'] == true)
          section.title: ProfileEntriesScreen(
            api: api,
            device: device,
            profile: profile,
            section: section,
            writable: _capabilities['profile.${section.name}.change'] == true,
            readOrder: _capabilities['profile.entryOrder.read'] == true,
            canOrder: _capabilities['profile.entryOrder.change'] == true,
            canLinkSkills:
                section == EntrySection.projects &&
                _capabilities['profile.projects.linkSkills'] == true &&
                _capabilities['profile.skills.change'] == true,
          ),
      if (_capabilities['profile.customSections.read'] == true)
        'Custom sections': CustomSectionsScreen(
          api: api,
          device: device,
          profile: profile,
          writable: customWrite,
          changeFormat: customFormat,
          current: () =>
              mounted &&
              identical(device, _device) &&
              profile == _profile &&
              _capabilities['profile.customSections.read'] == true &&
              (!customWrite ||
                  _capabilities['profile.customSections.change'] == true) &&
              (!customFormat ||
                  _capabilities['profile.customSections.format'] == true),
        ),
      if (_capabilities['profile.languages.read'] == true)
        'Languages': ProfileLanguagesScreen(
          api: api,
          device: device,
          profile: profile,
          writable: _capabilities['profile.languages.change'] == true,
        ),
    };
    Future<void> open(String label) async {
      if (!mounted || _busy || _profile != profile || _device != device) return;
      if (label == 'Base résumé PDF') {
        if (_capabilities['pdf.base'] == true) await _baseResume(profile);
        return;
      }
      if (label == 'Export tailored PDFs') {
        if (_capabilities['pdf.archive'] != true || _archive != null) return;
        final active = Completer<void>();
        _archive = active;
        try {
          await showDialog<void>(
            context: context,
            builder: (_) => PdfArchiveDialog(
              profileName: name,
              prepare: (cancel) => api.pdfArchive(device, profile, cancel),
              invalidated: active.future,
              current: () =>
                  mounted &&
                  _device == device &&
                  _profile == profile &&
                  _api == api &&
                  identical(_archive, active) &&
                  _capabilities['pdf.archive'] == true,
            ),
          );
        } finally {
          if (identical(_archive, active)) _invalidateArchive();
        }
        return;
      }
      if (label == 'Manage profiles') {
        final selected = await Navigator.push<String>(
          context,
          MaterialPageRoute(builder: (_) => screens[label]!),
        );
        if (!mounted || _profile != profile || _device != device) return;
        // A failed refresh retries only reads, never the confirmed write.
        _pendingSelection = selected;
        if (selected != null && selected != profile) {
          _profile = null;
          _items = [];
          _refreshDetailsScope();
        }
        await _run(_sync);
        return;
      }
      await Navigator.push<void>(
        context,
        MaterialPageRoute(builder: (_) => screens[label]!),
      );
      if (mounted &&
          _profile == profile &&
          _device == device &&
          (workspaceLabels.containsValue(label) ||
              (customFormat && label == 'Custom sections'))) {
        await _run(_sync);
      }
    }

    final base = _capabilities['pdf.base'] == true;
    final archive = _capabilities['pdf.archive'] == true;
    if (!base &&
        !archive &&
        (screens.length == 1 ||
            screens.length == 2 && screens.containsKey('Skills'))) {
      return Row(
        mainAxisSize: MainAxisSize.min,
        children: [
          if (screens.containsKey('Skills'))
            TextButton(
              onPressed: _busy ? null : () => open('Skills'),
              child: const Text('Skills'),
            ),
          IconButton(
            tooltip: 'Appearance',
            onPressed: _busy ? null : () => open('Appearance'),
            icon: const Icon(Icons.text_fields),
          ),
        ],
      );
    }
    return PopupMenuButton<String>(
      tooltip: 'Profile sections',
      enabled: !_busy,
      icon: const Icon(Icons.person_outline),
      onSelected: open,
      itemBuilder: (_) => [
        if (archive)
          const PopupMenuItem(
            value: 'Export tailored PDFs',
            child: Text('Export tailored PDFs'),
          ),
        if (base)
          const PopupMenuItem(
            value: 'Base résumé PDF',
            child: Text('Base résumé PDF'),
          ),
        for (final label in screens.keys)
          PopupMenuItem(value: label, child: Text(label)),
      ],
    );
  }

  @override
  Widget build(BuildContext context) {
    final connected = _device != null;
    return Scaffold(
      appBar: AppBar(
        title: Text(
          connected ? 'Live · ${_device!.origin.host}' : 'Live applications',
          overflow: TextOverflow.ellipsis,
        ),
        actions: connected
            ? [
                if (_browser)
                  IconButton(
                    tooltip: 'Connected apps',
                    icon: const Icon(Icons.devices_outlined),
                    onPressed: _busy
                        ? null
                        : () => showDialog<void>(
                            context: context,
                            builder: (_) =>
                                ConnectedApps(api: _api!, device: _device!),
                          ),
                  ),
                IconButton(
                  tooltip: 'Download server source (AGPL-3.0)',
                  icon: const Icon(Icons.code),
                  onPressed: () async {
                    final url = _device!.origin.resolve('/vitae-source.zip');
                    try {
                      if (await launchUrl(
                        url,
                        mode: LaunchMode.externalApplication,
                      )) {
                        return;
                      }
                    } catch (_) {
                      // Offer a copyable URL if the OS has no browser.
                    }
                    if (context.mounted) {
                      await showDialog<void>(
                        context: context,
                        builder: (_) => AlertDialog(
                          title: const Text('Download server source'),
                          content: SelectableText(url.toString()),
                        ),
                      );
                    }
                  },
                ),
                IconButton(
                  onPressed: _busy ? null : _retry,
                  icon: const Icon(Icons.refresh),
                  tooltip: 'Sync now',
                ),
                IconButton(
                  onPressed: _busy ? null : _disconnect,
                  icon: Icon(_browser ? Icons.logout : Icons.link_off),
                  tooltip: _browser ? 'Sign out' : 'Disconnect',
                ),
              ]
            : null,
      ),
      bottomNavigationBar: !connected || _profile == null
          ? null
          : NavigationBar(
              selectedIndex: _sections.indexOf(_section),
              onDestinationSelected: (index) => _navigate(_sections[index]),
              destinations: [
                const NavigationDestination(
                  icon: Icon(Icons.folder_outlined),
                  label: 'Track',
                  tooltip: 'Open applications',
                ),
                const NavigationDestination(
                  icon: Icon(Icons.description_outlined),
                  label: 'Docs',
                  tooltip: 'Open Proof Room',
                ),
                const NavigationDestination(
                  icon: Icon(Icons.calendar_today_outlined),
                  label: 'Week',
                  tooltip: 'Week ahead',
                ),
                if (_capabilities['dashboard.read'] == true)
                  const NavigationDestination(
                    icon: Icon(Icons.wb_sunny_outlined),
                    label: 'Today',
                  ),
                if (_sections.contains(_Section.inbox))
                  const NavigationDestination(
                    icon: Icon(Icons.mail_outline),
                    label: 'Inbox',
                  ),
                if (_sections.contains(_Section.find))
                  const NavigationDestination(
                    icon: Icon(Icons.search),
                    label: 'Find',
                  ),
              ],
            ),
      body: SafeArea(
        child: Column(
          children: [
            SizedBox(
              height: 2,
              child: _busy ? const LinearProgressIndicator() : null,
            ),
            if (_error != null)
              Padding(
                padding: const EdgeInsets.symmetric(horizontal: 16),
                child: Row(
                  children: [
                    Expanded(
                      child: Text(
                        _error!,
                        style: Theme.of(context).textTheme.bodySmall,
                      ),
                    ),
                    TextButton(
                      onPressed: _busy ? null : _retry,
                      child: const Text('Retry'),
                    ),
                  ],
                ),
              ),
            if (_ready && !connected) Expanded(child: _connect(context)),
            if (connected && _profile != null) ...[
              Padding(
                padding: const EdgeInsets.symmetric(horizontal: 20),
                child: Row(
                  children: [
                    Expanded(
                      child: DropdownButton<String>(
                        isExpanded: true,
                        value: _profile,
                        items: [
                          for (final entry in _profiles.entries)
                            DropdownMenuItem(
                              value: entry.key,
                              child: Text(
                                entry.value,
                                overflow: TextOverflow.ellipsis,
                              ),
                            ),
                        ],
                        onChanged: _busy
                            ? null
                            : (value) {
                                if (value == null || value == _profile) return;
                                _run(() => _sync(selected: value));
                              },
                      ),
                    ),
                    _profileMenu(_profile!),
                  ],
                ),
              ),
              Expanded(
                child: switch (_section) {
                  _Section.find => _find(),
                  _Section.inbox => _replyDesk(),
                  _Section.today =>
                    _dashboard == null
                        ? const SizedBox.shrink()
                        : DaybookScreen.live(
                            key: ValueKey(_profile),
                            live: (
                              items: _items,
                              dashboard: _dashboard!,
                              period: _period,
                              changePeriod: (value) =>
                                  setState(() => _period = value),
                              open: _details,
                            ),
                            onNewApplication:
                                !_busy &&
                                    _capabilities['applications.create'] == true
                                ? _newDraft
                                : null,
                            onOpenTrack: () => _navigate(_Section.track),
                            onOpenCalendar: () => _navigate(_Section.week),
                            onOpenDocs: () => _navigate(_Section.docs),
                          ),
                  _Section.week => WeekAheadScreen.live(
                    key: ValueKey(_profile),
                    items: _items,
                    onOpen: _details,
                  ),
                  _Section.docs => _proofApplications(),
                  _Section.track => FileCabinetScreen.live(
                    key: ValueKey(_profile),
                    liveItems: _items,
                    onReview: _capabilities['agentDrafts.read'] == true
                        ? _reviewDrafts
                        : null,
                    profileName: _profiles[_profile]!,
                    onOpen: _details,
                    onNewApplication:
                        !_busy && _capabilities['applications.create'] == true
                        ? _newDraft
                        : null,
                    onMove:
                        !_busy && _capabilities['applications.status'] == true
                        ? (item, stage) {
                            final firstSend =
                                item.sentAt == null &&
                                stage != DossierStage.draft &&
                                stage != DossierStage.declined;
                            if (firstSend &&
                                _capabilities['applications.firstSend'] !=
                                    true) {
                              setState(() {
                                _error =
                                    'This server cannot mark an application as sent. Update Vitae or use the web app.';
                              });
                              return;
                            }
                            if (_items.contains(item)) {
                              _run(() async {
                                String? channel;
                                if (firstSend &&
                                    _capabilities['workspace.applications.change'] ==
                                        true) {
                                  channel = await showDialog<String>(
                                    context: context,
                                    builder: (c) => SimpleDialog(
                                      title: const Text('How did you send it?'),
                                      children: [
                                        const Padding(
                                          padding: EdgeInsets.symmetric(
                                            horizontal: 24,
                                          ),
                                          child: Text(
                                            'This records the first send and saves a copy of your materials. No email will be sent.',
                                          ),
                                        ),
                                        for (final entry in const {
                                          'PORTAL': 'Company portal',
                                          'GMAIL': 'Gmail',
                                          'EMAIL': 'Other email',
                                          'OTHER': 'Other',
                                          '': 'Skip channel',
                                        }.entries)
                                          SimpleDialogOption(
                                            onPressed: () =>
                                                Navigator.pop(c, entry.key),
                                            child: Text(entry.value),
                                          ),
                                        SimpleDialogOption(
                                          onPressed: () => Navigator.pop(c),
                                          child: const Text('Cancel'),
                                        ),
                                      ],
                                    ),
                                  );
                                  if (channel == null ||
                                      !mounted ||
                                      !_items.contains(item)) {
                                    return;
                                  }
                                }
                                final device = _device!;
                                final profile = _profile!;
                                final moved = await _api!.move(
                                  device,
                                  profile,
                                  item,
                                  stage,
                                  sentVia: channel == '' ? null : channel,
                                );
                                if (!mounted ||
                                    !identical(device, _device) ||
                                    profile != _profile ||
                                    !_items.contains(item)) {
                                  return;
                                }
                                _replace(moved);
                                if (item.stage != DossierStage.interview &&
                                    moved.stage == DossierStage.interview &&
                                    moved.interviewAt == null &&
                                    _section == _Section.track &&
                                    _capabilities['applications.interviewDate'] ==
                                        true) {
                                  _details(moved);
                                }
                              });
                            }
                          }
                        : null,
                  ),
                },
              ),
            ],
          ],
        ),
      ),
    );
  }
}

@immutable
class _LiveDetailsScope {
  const _LiveDetailsScope({
    required this.api,
    required this.device,
    required this.profile,
    required this.application,
    required this.documentsEnabled,
    required this.activity,
    required this.changeActivity,
    required this.deleteNote,
    required this.tickPrep,
    required this.prepare,
    required this.prepareStatus,
    required this.checkRequirements,
    required this.requirementsStatus,
    required this.editDetails,
    required this.regenerationEnabled,
    required this.regenerationStatusEnabled,
    required this.documentAIStatusEnabled,
    required this.documentAILookup,
    required this.writeRevision,
    required this.parts,
    required this.undoRewrite,
    required this.undoEmailRewrite,
    required this.restoreGroup,
    required this.chat,
    required this.ask,
    required this.refineSet,
    required this.refineSetStatus,
    required this.postingReply,
    required this.messageDraft,
    required this.writeMessage,
    required this.messageStatus,
    required this.changeMessageDraft,
    required this.undoMessage,
    required this.generate,
    required this.pdf,
    required this.styles,
    required this.appearance,
    required this.changeAppearance,
    required this.sections,
    required this.sentCopy,
    required this.changeSections,
    required this.addSection,
    required this.createSection,
    required this.addItem,
    required this.entries,
    required this.gmail,
    required this.webApplication,
    required this.drafts,
    required this.reply,
    required this.mailStatus,
    required this.delivery,
    required this.calendar,
    required this.schedule,
    required this.interviewDate,
    required this.changeInterview,
    required this.refine,
    required this.refineUnit,
    required this.refineEmail,
    required this.emailAIStatus,
    required this.writeEmail,
    required this.emailWritingStatus,
  });

  final LiveApi api;
  final Device device;
  final String profile;
  final ApplicationItem application;
  final bool documentsEnabled;
  final bool activity,
      changeActivity,
      deleteNote,
      tickPrep,
      prepare,
      prepareStatus,
      checkRequirements,
      requirementsStatus;
  final bool editDetails;
  final bool regenerationEnabled;
  final bool regenerationStatusEnabled;
  final bool documentAIStatusEnabled;
  final bool documentAILookup;
  final String? writeRevision;
  final bool parts;
  final bool undoRewrite;
  final bool undoEmailRewrite;
  final bool restoreGroup;
  final bool chat, undoMessage;
  final bool ask, postingReply;
  final bool refineSet, refineSetStatus;
  final bool messageDraft, changeMessageDraft, writeMessage, messageStatus;
  final bool generate;
  final bool pdf;
  final bool styles;
  final bool appearance, changeAppearance;
  final bool sections, changeSections, addSection, createSection, addItem;
  final bool sentCopy;
  final DraftEntryAccess entries;
  final bool gmail;
  final bool webApplication;
  final bool drafts;
  final bool reply;
  final bool mailStatus;
  final bool delivery;
  final bool calendar;
  final bool schedule;
  final bool interviewDate;
  final bool changeInterview;
  final bool refine;
  final bool refineUnit;
  final bool refineEmail;
  final bool emailAIStatus;
  final bool writeEmail, emailWritingStatus;
}

class _DraftDialog extends StatefulWidget {
  const _DraftDialog({required this.canTrack});
  final bool canTrack;
  @override
  State<_DraftDialog> createState() => _DraftDialogState();
}

class _DraftDialogState extends State<_DraftDialog> {
  String company = '', role = '';
  @override
  Widget build(BuildContext context) => AlertDialog(
    title: const Text('New live draft'),
    content: SingleChildScrollView(
      child: Column(
        mainAxisSize: MainAxisSize.min,
        children: [
          if (widget.canTrack && company.isEmpty && role.isEmpty)
            TextButton.icon(
              onPressed: () => Navigator.pop(context, ('', '')),
              icon: const Icon(Icons.checklist),
              label: const Text('Just track it'),
            ),
          TextField(
            maxLength: 200,
            onChanged: (v) => setState(() => company = v.trim()),
            decoration: const InputDecoration(labelText: 'Company'),
          ),
          TextField(
            maxLength: 200,
            onChanged: (v) => setState(() => role = v.trim()),
            decoration: const InputDecoration(labelText: 'Role'),
          ),
        ],
      ),
    ),
    actions: [
      TextButton(
        onPressed: () => Navigator.pop(context),
        child: const Text('Cancel'),
      ),
      FilledButton(
        onPressed: company.isEmpty && role.isEmpty
            ? null
            : () => Navigator.pop(context, (company, role)),
        child: const Text('Save draft'),
      ),
    ],
  );
}
