import 'dart:math' as math;

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import '../data/demo_data.dart';
import '../design/tokens.dart';
import '../design/widgets.dart';
import 'application_sheets.dart';

class MatchDeckScreen extends StatefulWidget {
  const MatchDeckScreen({super.key, required this.repository});

  final DemoRepository repository;

  @override
  State<MatchDeckScreen> createState() => _MatchDeckScreenState();
}

class _MatchDeckScreenState extends State<MatchDeckScreen>
    with SingleTickerProviderStateMixin {
  late final AnimationController _controller;
  final _offset = ValueNotifier(Offset.zero);
  late Offset _start;
  late Offset _target;
  bool _flinging = false;
  bool _showSaved = false;
  int _index = 0;
  int _discoverIndex = 0;

  @override
  void initState() {
    super.initState();
    _controller =
        AnimationController(
          vsync: this,
          duration: const Duration(milliseconds: 280),
        )..addListener(() {
          final curve = _flinging ? Curves.easeOutQuad : Curves.easeOutCubic;
          _offset.value = Offset.lerp(
            _start,
            _target,
            curve.transform(_controller.value),
          )!;
        });
  }

  @override
  void dispose() {
    _controller.dispose();
    _offset.dispose();
    super.dispose();
  }

  List<JobPost> _jobs() {
    if (_showSaved) {
      return widget.repository.savedJobs;
    }
    return widget.repository.visibleJobs;
  }

  void _animateTo(Offset end, VoidCallback? onComplete, {double velocity = 0}) {
    if (_flinging) return;
    _controller.stop();
    _start = _offset.value;
    _target = end;
    _flinging = onComplete != null;
    void finish() {
      if (!mounted) return;
      _offset.value = Offset.zero;
      _flinging = false;
      onComplete?.call();
    }

    if (dossierReduceMotion(context) || _start == end) {
      finish();
      return;
    }
    final distance = (end - _start).distance;
    _controller.duration = Duration(
      milliseconds: _flinging
          ? (distance * 1000 / math.max(velocity.abs(), 1650))
                .clamp(125, 260)
                .round()
          : 190,
    );
    _controller.forward(from: 0).then((_) => finish());
  }

  void _commit(bool save, {double velocity = 0}) {
    final jobs = _jobs();
    if (_index >= jobs.length || _flinging) return;
    final index = _index;
    final job = jobs[index];
    final direction = save ? 1.0 : -1.0;
    final width = MediaQuery.sizeOf(context).width;
    HapticFeedback.selectionClick();
    _animateTo(Offset(direction * width * 1.2, 24), () {
      if (!mounted) return;
      final messenger = ScaffoldMessenger.of(context)..removeCurrentSnackBar();
      if (_showSaved) {
        if (save) {
          setState(() => _index = (index + 1) % jobs.length);
        } else {
          widget.repository.toggleJobSaved(job.id);
          setState(
            () => _index = math.max(0, math.min(index, jobs.length - 2)),
          );
        }
        return;
      }
      if (save) {
        if (!job.saved) widget.repository.toggleJobSaved(job.id);
        setState(() => _index = index + 1);
        messenger.showSnackBar(
          SnackBar(
            behavior: SnackBarBehavior.floating,
            margin: const EdgeInsets.fromLTRB(12, 0, 12, 82),
            content: Text('${job.company} saved to Positions · demo data'),
          ),
        );
      } else {
        widget.repository.skipJob(job.id);
        setState(() => _index = index);
        messenger.showSnackBar(
          SnackBar(
            behavior: SnackBarBehavior.floating,
            margin: const EdgeInsets.fromLTRB(12, 0, 12, 82),
            content: Text('${job.company} skipped'),
            action: SnackBarAction(
              label: 'Undo',
              onPressed: () {
                if (!mounted) return;
                widget.repository.undoSkip(job.id);
                if (_showSaved) {
                  _discoverIndex = index;
                } else if (!_flinging) {
                  setState(() => _index = index);
                }
              },
            ),
          ),
        );
      }
    }, velocity: velocity);
  }

  void _dragEnd(DragEndDetails details) {
    if (_flinging) return;
    final velocity = details.primaryVelocity ?? 0;
    final dx = _offset.value.dx;
    if (dx.abs() > 82 || velocity.abs() > 650) {
      _commit(velocity.abs() > 650 ? velocity > 0 : dx > 0, velocity: velocity);
    } else {
      _animateTo(Offset.zero, null);
    }
  }

  void _selectDeck(bool saved) {
    if (_flinging || _showSaved == saved) return;
    _controller.stop();
    _offset.value = Offset.zero;
    setState(() {
      if (saved) _discoverIndex = _index;
      _showSaved = saved;
      _index = saved ? 0 : _discoverIndex;
    });
  }

  void _showDetails(JobPost job) {
    final palette = DossierScope.of(context).palette;
    showDossierSheet<void>(
      context,
      Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: <Widget>[
          Row(
            children: <Widget>[
              Expanded(child: StageBadge(DossierStage.screening, filled: true)),
              IconButton(
                onPressed: () => Navigator.pop(context),
                icon: const Icon(Icons.close),
                tooltip: 'Close',
              ),
            ],
          ),
          Text(job.company, style: Theme.of(context).textTheme.displaySmall),
          const SizedBox(height: 5),
          Text(
            job.role,
            style: Theme.of(
              context,
            ).textTheme.titleMedium?.copyWith(color: palette.muted),
          ),
          const SizedBox(height: 14),
          Text(
            '${job.location} · ${job.source} · ${job.postedLabel}',
            style: Theme.of(context).textTheme.bodySmall,
          ),
          const SizedBox(height: 18),
          PaperCard(
            child: Text(
              job.matchSummary,
              style: Theme.of(
                context,
              ).textTheme.bodyMedium?.copyWith(height: 1.6),
            ),
          ),
          const SizedBox(height: 18),
          const SectionHeading('Requirements'),
          const SizedBox(height: 10),
          ...job.requirements.map(
            (requirement) => Padding(
              padding: const EdgeInsets.symmetric(vertical: 5),
              child: Row(
                children: <Widget>[
                  Icon(
                    Icons.check_circle_outline,
                    size: 17,
                    color: palette.success,
                  ),
                  const SizedBox(width: 9),
                  Expanded(child: Text(requirement)),
                ],
              ),
            ),
          ),
          const SizedBox(height: 20),
          SizedBox(
            width: double.infinity,
            child: primaryButton(
              context,
              'Start application',
              () => showNewApplication(
                context,
                widget.repository,
                initialJob: job,
              ),
              icon: Icons.arrow_forward,
            ),
          ),
          const SizedBox(height: 8),
          Center(
            child: Text(
              'Demo mode · no posting is sent anywhere',
              style: Theme.of(context).textTheme.bodySmall,
            ),
          ),
        ],
      ),
    );
  }

  Widget _jobCard(JobPost job, {required bool foreground}) {
    final palette = DossierScope.of(context).palette;
    return PaperCard(
      raised: foreground,
      padding: const EdgeInsets.all(19),
      child: SingleChildScrollView(
        physics: foreground
            ? const BouncingScrollPhysics()
            : const NeverScrollableScrollPhysics(),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: <Widget>[
            Row(
              children: <Widget>[
                DossierIcon(
                  'track',
                  size: 25,
                  color: palette.stageColor(DossierStage.sent),
                  fallback: Icons.work_outline,
                ),
                const SizedBox(width: 9),
                Expanded(
                  child: Text(
                    job.company,
                    style: Theme.of(context).textTheme.titleMedium,
                    overflow: TextOverflow.ellipsis,
                  ),
                ),
                Container(
                  padding: const EdgeInsets.symmetric(
                    horizontal: 9,
                    vertical: 6,
                  ),
                  decoration: BoxDecoration(
                    color: palette.stageTint(DossierStage.accepted),
                    borderRadius: BorderRadius.circular(20),
                  ),
                  child: Text(
                    '${job.matchScore}% match',
                    style: Theme.of(
                      context,
                    ).textTheme.labelMedium?.copyWith(color: palette.success),
                  ),
                ),
              ],
            ),
            const SizedBox(height: 4),
            InkArtwork(
              kind: InkArtKind.plane,
              animate: false,
              height: 92,
              semanticLabel: 'A paper plane drawn in ink',
            ),
            Text(job.role, style: Theme.of(context).textTheme.headlineMedium),
            const SizedBox(height: 6),
            Text(
              {...job.location.split(' · '), job.mode}.join(' · '),
              style: Theme.of(context).textTheme.bodySmall,
            ),
            const SizedBox(height: 13),
            Text(
              job.matchSummary,
              style: Theme.of(context).textTheme.bodyMedium?.copyWith(
                height: 1.55,
                color: palette.document,
              ),
            ),
            const SizedBox(height: 14),
            Wrap(
              spacing: 7,
              runSpacing: 7,
              children: job.requirements.take(4).map((requirement) {
                return Container(
                  padding: const EdgeInsets.symmetric(
                    horizontal: 9,
                    vertical: 6,
                  ),
                  decoration: BoxDecoration(
                    color: palette.track,
                    borderRadius: BorderRadius.circular(7),
                  ),
                  child: Text(
                    requirement,
                    style: Theme.of(context).textTheme.bodySmall,
                  ),
                );
              }).toList(),
            ),
            const SizedBox(height: 12),
            if (foreground)
              TextButton(
                onPressed: () => _showDetails(job),
                child: const Text('See full requirements'),
              ),
          ],
        ),
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    final palette = DossierScope.of(context).palette;
    final jobs = _jobs();
    final index = _index;
    final current = index >= jobs.length ? null : jobs[index];
    final next = jobs.length > index + 1
        ? jobs[index + 1]
        : _showSaved && jobs.length > 1
        ? jobs.first
        : null;
    final content = Column(
      children: <Widget>[
        Padding(
          padding: const EdgeInsets.fromLTRB(20, 10, 20, 0),
          child: Row(
            children: <Widget>[
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: <Widget>[
                    Text(
                      'Agent picks · demo matches',
                      style: Theme.of(context).textTheme.bodySmall,
                    ),
                    const SizedBox(height: 4),
                    Text(
                      'Find work',
                      style: Theme.of(context).textTheme.displaySmall,
                    ),
                  ],
                ),
              ),
              if (MediaQuery.sizeOf(context).width < 430)
                const DemoBanner(compact: true),
            ],
          ),
        ),
        Padding(
          padding: const EdgeInsets.fromLTRB(20, 12, 20, 4),
          child: Wrap(
            spacing: 8,
            runSpacing: 8,
            crossAxisAlignment: WrapCrossAlignment.center,
            children: <Widget>[
              ChoiceChip(
                label: const Text('Discover'),
                selected: !_showSaved,
                showCheckmark: false,
                onSelected: (_) => _selectDeck(false),
              ),
              ChoiceChip(
                label: Text('Saved (${widget.repository.savedJobs.length})'),
                selected: _showSaved,
                showCheckmark: false,
                onSelected: (_) => _selectDeck(true),
              ),
              Text(
                current == null ? '0 cards' : '${index + 1} / ${jobs.length}',
                style: Theme.of(context).textTheme.bodySmall,
              ),
            ],
          ),
        ),
        Expanded(
          child: Padding(
            padding: const EdgeInsets.fromLTRB(20, 10, 20, 0),
            child: current == null
                ? SingleChildScrollView(
                    child: EmptyState(
                      title: _showSaved
                          ? 'No saved positions yet'
                          : 'You are all caught up',
                      message: _showSaved
                          ? 'Swipe right or use Save job to keep a position here.'
                          : 'New matches will appear here when a source is connected.',
                      icon: _showSaved
                          ? Icons.bookmark_border
                          : Icons.check_circle_outline,
                      action: _showSaved
                          ? null
                          : secondaryButton(context, 'Restore demo deck', () {
                              widget.repository.resetJobs();
                              setState(() => _index = 0);
                            }),
                    ),
                  )
                : _deck(current, next, palette),
          ),
        ),
        Padding(
          padding: const EdgeInsets.fromLTRB(20, 12, 20, 18),
          child: Row(
            children: [
              Expanded(
                child: secondaryButton(
                  context,
                  _showSaved ? 'Remove' : 'Skip',
                  current == null ? null : () => _commit(false),
                  icon: Icons.close,
                ),
              ),
              const SizedBox(width: 12),
              Expanded(
                child: primaryButton(
                  context,
                  _showSaved
                      ? 'Next'
                      : current?.saved == true
                      ? 'Saved · Next'
                      : 'Save job',
                  current == null ? null : () => _commit(true),
                  icon: _showSaved
                      ? Icons.arrow_forward
                      : Icons.bookmark_outline,
                ),
              ),
            ],
          ),
        ),
      ],
    );
    return LayoutBuilder(
      builder: (context, constraints) {
        final minimum = 470.0 * MediaQuery.of(context).textScaler.scale(1);
        if (constraints.maxHeight >= minimum) {
          return content;
        }
        return SingleChildScrollView(
          child: SizedBox(height: minimum, child: content),
        );
      },
    );
  }

  Widget _deck(JobPost current, JobPost? next, DossierPalette palette) {
    final back = next == null
        ? null
        : ExcludeSemantics(
            child: RepaintBoundary(child: _jobCard(next, foreground: false)),
          );
    final reduced = dossierReduceMotion(context);
    return ValueListenableBuilder<Offset>(
      valueListenable: _offset,
      child: RepaintBoundary(
        key: ValueKey(current.id),
        child: _jobCard(current, foreground: true),
      ),
      builder: (context, offset, front) {
        final reveal = (offset.dx.abs() / 260).clamp(0.0, 1.0);
        return Stack(
          children: <Widget>[
            if (back != null)
              Positioned.fill(
                child: Transform.scale(
                  scale: reduced ? 1 : 0.95 + reveal * 0.05,
                  alignment: Alignment.bottomCenter,
                  child: back,
                ),
              ),
            Positioned.fill(
              child: GestureDetector(
                onHorizontalDragStart: (_) {
                  if (!_flinging) _controller.stop();
                },
                onHorizontalDragUpdate: (details) {
                  if (_flinging) return;
                  _offset.value += details.delta;
                },
                onHorizontalDragEnd: _dragEnd,
                onHorizontalDragCancel: () => _animateTo(Offset.zero, null),
                child: Transform.translate(
                  offset: offset,
                  child: Transform.rotate(
                    angle: reduced ? 0 : (offset.dx / 1750).clamp(-0.16, 0.16),
                    child: front,
                  ),
                ),
              ),
            ),
            Positioned(
              left: 0,
              right: 0,
              bottom: 8,
              child: IgnorePointer(
                child: Opacity(
                  opacity: math.min(1, offset.dx.abs() / 130).toDouble(),
                  child: Text(
                    offset.dx >= 0
                        ? (_showSaved ? 'NEXT' : 'SAVE')
                        : (_showSaved ? 'REMOVE' : 'SKIP'),
                    textAlign: TextAlign.center,
                    style: TextStyle(
                      color: offset.dx >= 0 ? palette.success : palette.danger,
                      fontWeight: FontWeight.w800,
                      letterSpacing: 0.18,
                    ),
                  ),
                ),
              ),
            ),
          ],
        );
      },
    );
  }
}
