import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import '../data/demo_data.dart';
import '../design/tokens.dart';
import '../design/widgets.dart';
import 'application_sheets.dart';

class FileCabinetScreen extends StatefulWidget {
  const FileCabinetScreen({
    super.key,
    required DemoRepository this.repository,
    required this.onNewApplication,
  }) : liveItems = null,
       onReview = null,
       profileName = 'Jane Doe',
       onMove = null,
       onOpen = null;

  const FileCabinetScreen.live({
    super.key,
    this.onReview,
    required List<ApplicationItem> this.liveItems,
    required this.profileName,
    required this.onNewApplication,
    required this.onMove,
    required this.onOpen,
  }) : repository = null;

  final DemoRepository? repository;
  final List<ApplicationItem>? liveItems;
  final String profileName;
  final VoidCallback? onNewApplication;
  final VoidCallback? onReview;
  final void Function(ApplicationItem, DossierStage)? onMove;
  final ValueChanged<ApplicationItem>? onOpen;
  List<ApplicationItem> get items => liveItems ?? repository!.applications;

  @override
  State<FileCabinetScreen> createState() => _FileCabinetScreenState();
}

class _FileCabinetScreenState extends State<FileCabinetScreen> {
  final _searchController = TextEditingController();
  DossierStage? _expanded;
  bool _listMode = false;
  bool _showClosed = false;
  String _query = '';

  static const _stages = <DossierStage>[
    DossierStage.offer,
    DossierStage.interview,
    DossierStage.screening,
    DossierStage.sent,
    DossierStage.draft,
  ];

  @override
  void dispose() {
    _searchController.dispose();
    super.dispose();
  }

  List<ApplicationItem> _filtered() {
    final query = _query.trim().toLowerCase();
    return widget.items.where((item) {
      if (query.isEmpty) return true;
      return item.company.toLowerCase().contains(query) ||
          item.role.toLowerCase().contains(query);
    }).toList();
  }

  void _changeStage(ApplicationItem application, DossierStage stage) {
    if (application.stage == stage) return;
    HapticFeedback.selectionClick();
    if (widget.liveItems != null) {
      widget.onMove?.call(application, stage);
      return;
    }
    widget.repository!.moveApplication(application.id, stage);
    ScaffoldMessenger.of(context).showSnackBar(
      SnackBar(
        content: Text(
          '${application.company} moved to ${stage.label} · demo data',
        ),
      ),
    );
  }

  Widget _applicationRow(ApplicationItem application, {bool showStage = true}) {
    final palette = DossierScope.of(context).palette;
    return Column(
      children: <Widget>[
        Pressable(
          onTap: () {
            if (widget.liveItems != null) {
              widget.onOpen?.call(application);
            } else {
              showApplicationDetail(
                context,
                widget.repository!,
                application.id,
              );
            }
          },
          semanticLabel: 'Open ${application.company} application',
          padding: const EdgeInsets.symmetric(vertical: 11, horizontal: 2),
          child: Row(
            children: <Widget>[
              Container(
                width: 38,
                height: 38,
                decoration: BoxDecoration(
                  color: palette.stageTint(application.stage),
                  borderRadius: BorderRadius.circular(10),
                ),
                alignment: Alignment.center,
                child: Text(
                  application.company.isEmpty ? '?' : application.company[0],
                  style: Theme.of(context).textTheme.titleMedium?.copyWith(
                    fontFamily: DossierScope.of(context).settings.headingFont,
                  ),
                ),
              ),
              const SizedBox(width: 11),
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: <Widget>[
                    Text(
                      application.company,
                      style: Theme.of(context).textTheme.titleSmall,
                      overflow: TextOverflow.ellipsis,
                    ),
                    const SizedBox(height: 2),
                    Text(
                      application.role,
                      style: Theme.of(context).textTheme.bodySmall,
                      overflow: TextOverflow.ellipsis,
                    ),
                    if (showStage)
                      Padding(
                        padding: const EdgeInsets.only(top: 5),
                        child: StageBadge(application.stage),
                      ),
                  ],
                ),
              ),
              if (widget.liveItems == null || widget.onMove != null)
                PopupMenuButton<DossierStage>(
                  tooltip: 'Change stage for ${application.company}',
                  icon: Icon(Icons.more_horiz, color: palette.muted),
                  onSelected: (stage) => _changeStage(application, stage),
                  itemBuilder: (context) => DossierStage.values.map((stage) {
                    return PopupMenuItem<DossierStage>(
                      value: stage,
                      child: SizedBox(
                        height: 48,
                        child: Row(
                          children: <Widget>[
                            StageBadge(stage, showLabel: false),
                            const SizedBox(width: 9),
                            Text(stage.label),
                            if (stage == application.stage) ...<Widget>[
                              const Spacer(),
                              const Icon(Icons.check, size: 17),
                            ],
                          ],
                        ),
                      ),
                    );
                  }).toList(),
                ),
            ],
          ),
        ),
        Divider(color: palette.line),
      ],
    );
  }

  Widget _folder(DossierStage stage, List<ApplicationItem> items, int index) {
    final palette = DossierScope.of(context).palette;
    final expanded = _expanded == stage;
    final representative = items.isEmpty
        ? 'No applications'
        : items.first.company;
    return Entrance(
      index: index,
      child: Padding(
        padding: const EdgeInsets.only(bottom: 13),
        child: Column(
          children: <Widget>[
            Container(
              height: 8,
              margin: const EdgeInsets.symmetric(horizontal: 13),
              decoration: BoxDecoration(
                color: palette.stageTint(stage),
                borderRadius: const BorderRadius.vertical(
                  top: Radius.circular(9),
                ),
                border: Border.all(color: palette.lineCard),
              ),
            ),
            PaperCard(
              color: palette.card,
              borderColor: expanded
                  ? palette.stageColor(stage).withValues(alpha: 0.45)
                  : palette.lineCard,
              padding: EdgeInsets.zero,
              child: Column(
                children: <Widget>[
                  Pressable(
                    onTap: () =>
                        setState(() => _expanded = expanded ? null : stage),
                    semanticLabel:
                        '${expanded ? 'Close ' : 'Open '}${stage.label} folder',
                    borderRadius: 12,
                    padding: const EdgeInsets.all(15),
                    child: Row(
                      children: <Widget>[
                        DossierIcon(
                          'folder',
                          size: 27,
                          color: palette.stageColor(stage),
                          fallback: Icons.folder_outlined,
                        ),
                        const SizedBox(width: 12),
                        Expanded(
                          child: Column(
                            crossAxisAlignment: CrossAxisAlignment.start,
                            children: <Widget>[
                              StageBadge(stage, filled: true),
                              const SizedBox(height: 6),
                              Text(
                                representative,
                                style: Theme.of(context).textTheme.titleSmall,
                                overflow: TextOverflow.ellipsis,
                              ),
                            ],
                          ),
                        ),
                        Text(
                          items.length.toString(),
                          style: Theme.of(context).textTheme.headlineSmall,
                        ),
                        const SizedBox(width: 8),
                        AnimatedRotation(
                          turns: expanded ? 0.5 : 0,
                          duration: dossierDuration(
                            context,
                            const Duration(milliseconds: 240),
                          ),
                          child: Icon(
                            Icons.keyboard_arrow_down,
                            color: palette.muted,
                          ),
                        ),
                      ],
                    ),
                  ),
                  AnimatedCrossFade(
                    duration: dossierDuration(
                      context,
                      const Duration(milliseconds: 280),
                    ),
                    crossFadeState: expanded
                        ? CrossFadeState.showSecond
                        : CrossFadeState.showFirst,
                    firstChild: const SizedBox(
                      width: double.infinity,
                      height: 0,
                    ),
                    secondChild: Container(
                      width: double.infinity,
                      padding: const EdgeInsets.fromLTRB(15, 0, 8, 10),
                      decoration: BoxDecoration(
                        border: Border(top: BorderSide(color: palette.line)),
                      ),
                      child: items.isEmpty
                          ? Padding(
                              padding: const EdgeInsets.symmetric(vertical: 18),
                              child: Text(
                                'No applications in this stage.',
                                style: Theme.of(context).textTheme.bodySmall,
                              ),
                            )
                          : Column(
                              children: items
                                  .map(
                                    (item) =>
                                        _applicationRow(item, showStage: false),
                                  )
                                  .toList(),
                            ),
                    ),
                  ),
                ],
              ),
            ),
          ],
        ),
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    final filtered = _filtered();
    final closed = filtered.where((item) => item.stage.isClosed).toList();
    return Column(
      children: <Widget>[
        Padding(
          padding: const EdgeInsets.fromLTRB(20, 10, 12, 0),
          child: Row(
            children: <Widget>[
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: <Widget>[
                    Text(
                      '${widget.profileName} / ${widget.items.length} applications',
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: Theme.of(context).textTheme.bodySmall,
                    ),
                    const SizedBox(height: 4),
                    Text(
                      'Applications',
                      style: Theme.of(context).textTheme.displaySmall,
                    ),
                  ],
                ),
              ),
              IconButton(
                onPressed: widget.onNewApplication,
                icon: const Icon(Icons.add),
                tooltip: 'New application',
              ),
            ],
          ),
        ),
        if (widget.onReview != null)
          Padding(
            padding: const EdgeInsets.symmetric(horizontal: 20),
            child: Align(
              alignment: Alignment.centerLeft,
              child: TextButton.icon(
                onPressed: widget.onReview,
                icon: const Icon(Icons.fact_check_outlined),
                label: const Text('Agent drafts'),
              ),
            ),
          ),
        Padding(
          padding: const EdgeInsets.fromLTRB(20, 14, 20, 8),
          child: TextField(
            controller: _searchController,
            onChanged: (value) => setState(() => _query = value),
            decoration: InputDecoration(
              hintText: 'Search company or role',
              prefixIcon: const Icon(Icons.search, size: 20),
              suffixIcon: _query.isEmpty
                  ? null
                  : IconButton(
                      onPressed: () {
                        _searchController.clear();
                        setState(() => _query = '');
                      },
                      icon: const Icon(Icons.close, size: 18),
                      tooltip: 'Clear search',
                    ),
            ),
          ),
        ),
        Padding(
          padding: const EdgeInsets.symmetric(horizontal: 20),
          child: Wrap(
            spacing: 8,
            runSpacing: 8,
            crossAxisAlignment: WrapCrossAlignment.center,
            children: <Widget>[
              ChoiceChip(
                label: const Text('Folders'),
                selected: !_listMode,
                onSelected: (_) => setState(() => _listMode = false),
                showCheckmark: false,
              ),
              ChoiceChip(
                label: const Text('List'),
                selected: _listMode,
                onSelected: (_) => setState(() => _listMode = true),
                showCheckmark: false,
              ),
              TextButton(
                onPressed: () => setState(() => _showClosed = !_showClosed),
                child: Text(
                  _showClosed ? 'Hide closed' : 'Closed (${closed.length})',
                ),
              ),
            ],
          ),
        ),
        const SizedBox(height: 8),
        Expanded(
          child: AnimatedSwitcher(
            duration: dossierDuration(
              context,
              const Duration(milliseconds: 240),
            ),
            child: _listMode
                ? ListView(
                    key: const ValueKey('application-list'),
                    padding: const EdgeInsets.fromLTRB(20, 4, 12, 28),
                    children: <Widget>[
                      if (filtered.isEmpty)
                        const EmptyState(
                          title: 'No matches',
                          message: 'Try another company or role.',
                          icon: Icons.search_off_outlined,
                        )
                      else
                        ...filtered
                            .where((item) => !item.stage.isClosed)
                            .map((item) => _applicationRow(item)),
                      if (_showClosed && closed.isNotEmpty) ...<Widget>[
                        const SizedBox(height: 14),
                        const SectionHeading('Closed'),
                        ...closed.map((item) => _applicationRow(item)),
                      ],
                    ],
                  )
                : ListView(
                    key: const ValueKey('application-folders'),
                    padding: const EdgeInsets.fromLTRB(20, 4, 20, 28),
                    children: <Widget>[
                      ..._stages.asMap().entries.map((entry) {
                        final items = filtered
                            .where((item) => item.stage == entry.value)
                            .toList();
                        return _folder(entry.value, items, entry.key);
                      }),
                      if (_showClosed)
                        PaperCard(
                          padding: EdgeInsets.zero,
                          child: ExpansionTile(
                            title: const Text('Closed applications'),
                            subtitle: Text(
                              '${closed.length} outcomes kept',
                              style: Theme.of(context).textTheme.bodySmall,
                            ),
                            children: closed.isEmpty
                                ? <Widget>[
                                    const Padding(
                                      padding: EdgeInsets.all(18),
                                      child: Text('No closed applications.'),
                                    ),
                                  ]
                                : closed
                                      .map(
                                        (item) => Padding(
                                          padding: const EdgeInsets.symmetric(
                                            horizontal: 12,
                                          ),
                                          child: _applicationRow(item),
                                        ),
                                      )
                                      .toList(),
                          ),
                        ),
                    ],
                  ),
          ),
        ),
      ],
    );
  }
}
