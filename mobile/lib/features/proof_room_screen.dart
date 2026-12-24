import 'dart:math' as math;

import 'package:flutter/foundation.dart' show kIsWeb;
import 'package:flutter/material.dart';

import '../data/demo_data.dart';
import '../design/tokens.dart';
import '../design/widgets.dart';
import 'live_screen.dart';

class ProofRoomScreen extends StatefulWidget {
  const ProofRoomScreen({super.key, required this.repository});

  final DemoRepository repository;

  @override
  State<ProofRoomScreen> createState() => _ProofRoomScreenState();
}

class _Draft {
  int version = 3;
  String? text;
  String? previous;
  String lastChange = '';
}

class _ProofRoomScreenState extends State<ProofRoomScreen> {
  String _selectedId = 'northstar';
  String _documentFont = 'Newsreader';
  bool _letter = false;
  final _drafts = <(String, bool), _Draft>{};
  _Draft get _draft => _drafts.putIfAbsent((_selectedId, _letter), _Draft.new);
  int get _version => _draft.version;

  ApplicationItem? get _selected {
    final application = widget.repository.applicationById(_selectedId);
    if (application != null) return application;
    final applications = widget.repository.applications;
    return applications.isEmpty ? null : applications.first;
  }

  String _defaultText(ApplicationItem application) {
    if (_letter) {
      return 'Dear ${application.company} team,\n\nI design tools that make complex work easier to navigate. At Northwind Logistics, I worked with dispatchers to understand where they lost time and redesigned the workflow around their priorities.\n\nI would welcome the chance to discuss how I could help your team.\n\nBest regards,\nJane Doe';
    }
    return 'EXPERIENCE\n\nNorthwind Logistics\nSenior Product Designer\nLed end-to-end design for complex logistics tools, from research through delivery.\n\nFieldnote\nProduct Designer\nBuilt collaborative research and prototyping workflows.\n\nSKILLS\n\nPrototyping · User research · Design systems · Accessibility';
  }

  String _text(ApplicationItem application) =>
      _draft.text ?? _defaultText(application);

  void _selectApplication(String id) {
    setState(() {
      _selectedId = id;
    });
  }

  void _toggleDocument(bool letter) {
    if (_letter == letter) return;
    setState(() {
      _letter = letter;
    });
  }

  void _applyRefinement(String instruction) {
    final application = _selected;
    if (application == null) return;
    final oldText = _text(application);
    final addition = instruction.trim().isEmpty
        ? 'I would bring a calm, evidence-led approach to this team.'
        : instruction.trim();
    setState(() {
      _draft.previous = oldText;
      _draft.text = '$oldText\n\n$addition';
      _draft.version++;
      _draft.lastChange = addition;
    });
    ScaffoldMessenger.of(context).showSnackBar(
      const SnackBar(
        content: Text('Example edit applied to this demo document'),
      ),
    );
  }

  void _restore() {
    if (_draft.previous == null) return;
    setState(() {
      _draft.text = _draft.previous;
      _draft.version--;
      _draft.previous = null;
      _draft.lastChange = 'Restored the previous version';
    });
  }

  void _refine() {
    showDossierSheet<void>(
      context,
      _RefinementSheet(onApply: _applyRefinement),
    );
  }

  void _preview() {
    final application = _selected;
    if (application == null) return;
    showDossierSheet<void>(
      context,
      Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: <Widget>[
          Row(
            children: <Widget>[
              Expanded(
                child: Text(
                  _letter ? 'Cover letter' : 'Resume',
                  style: Theme.of(context).textTheme.headlineMedium,
                ),
              ),
              IconButton(
                onPressed: () => Navigator.pop(context),
                icon: const Icon(Icons.close),
                tooltip: 'Close',
              ),
            ],
          ),
          const SizedBox(height: 12),
          Center(
            child: SizedBox(
              height: 480,
              child: InteractiveViewer(
                minScale: 1,
                maxScale: 2.5,
                child: _DocumentPage(
                  application: application,
                  letter: _letter,
                  text: _text(application),
                  version: _version,
                  fontFamily: _documentFont,
                  onTap: null,
                ),
              ),
            ),
          ),
          const SizedBox(height: 12),
          Text(
            'Pinch to zoom · demo document, not a generated PDF',
            style: Theme.of(context).textTheme.bodySmall,
          ),
        ],
      ),
    );
  }

  Widget _liveButton() => IconButton(
    icon: const Icon(Icons.cloud_outlined),
    tooltip: 'Open live Proof Room',
    onPressed: () => Navigator.of(context).push(
      MaterialPageRoute<void>(
        builder: (_) => const LiveScreen(openProofRoom: true),
      ),
    ),
  );

  @override
  Widget build(BuildContext context) {
    final scope = DossierScope.of(context);
    final palette = scope.palette;
    final application = _selected;
    final applications = widget.repository.applications;
    if (application == null) {
      return ListView(
        children: [
          if (!kIsWeb) _liveButton(),
          const EmptyState(
            title: 'No documents yet',
            message:
                'Create an application to see its tailored resume and cover letter.',
            icon: Icons.description_outlined,
          ),
        ],
      );
    }
    return ListView(
      padding: const EdgeInsets.fromLTRB(20, 10, 20, 30),
      children: <Widget>[
        Entrance(
          child: Row(
            children: <Widget>[
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(
                      application.company,
                      style: Theme.of(context).textTheme.bodySmall,
                    ),
                    const SizedBox(height: 4),
                    Text(
                      'Your documents',
                      style: Theme.of(context).textTheme.displaySmall,
                    ),
                  ],
                ),
              ),
              const DemoBanner(compact: true),
              if (!kIsWeb) _liveButton(),
            ],
          ),
        ),
        const SizedBox(height: 16),
        Entrance(
          index: 1,
          child: DropdownButtonFormField<String>(
            initialValue: application.id,
            isExpanded: true,
            decoration: const InputDecoration(labelText: 'Application'),
            items: applications
                .map(
                  (item) => DropdownMenuItem<String>(
                    value: item.id,
                    child: Text(
                      '${item.company} · ${item.role}',
                      overflow: TextOverflow.ellipsis,
                    ),
                  ),
                )
                .toList(),
            onChanged: (value) {
              if (value != null) _selectApplication(value);
            },
          ),
        ),
        const SizedBox(height: 14),
        Entrance(
          index: 2,
          child: Container(
            padding: const EdgeInsets.all(4),
            decoration: BoxDecoration(
              color: palette.paper,
              borderRadius: BorderRadius.circular(11),
              border: Border.all(color: palette.lineField),
            ),
            child: Row(
              children: <Widget>[
                Expanded(
                  child: _DocumentTab(
                    label: 'Resume',
                    selected: !_letter,
                    onTap: () => _toggleDocument(false),
                  ),
                ),
                Expanded(
                  child: _DocumentTab(
                    label: 'Cover letter',
                    selected: _letter,
                    onTap: () => _toggleDocument(true),
                  ),
                ),
              ],
            ),
          ),
        ),
        const SizedBox(height: 8),
        Entrance(
          index: 3,
          child: LayoutBuilder(
            builder: (context, constraints) {
              final width = math
                  .min(290.0, constraints.maxWidth - 8)
                  .toDouble();
              return Center(
                child: SizedBox(
                  height: 394,
                  child: Stack(
                    alignment: Alignment.center,
                    children: <Widget>[
                      Positioned(
                        top: 12,
                        child: Transform.rotate(
                          angle: 0.07,
                          child: ExcludeSemantics(
                            child: Container(
                              width: width,
                              height: 370,
                              decoration: BoxDecoration(
                                color: Color.alphaBlend(
                                  const Color(0x73FFFEFA),
                                  palette.surface,
                                ),
                                borderRadius: BorderRadius.circular(3),
                                border: Border.all(color: palette.lineCard),
                              ),
                            ),
                          ),
                        ),
                      ),
                      AnimatedSwitcher(
                        duration: dossierDuration(
                          context,
                          const Duration(milliseconds: 240),
                        ),
                        switchInCurve: Curves.easeOutCubic,
                        switchOutCurve: Curves.easeInQuad,
                        transitionBuilder: (child, animation) {
                          return FadeTransition(
                            opacity: animation,
                            child: RotationTransition(
                              turns: Tween<double>(
                                begin: -0.012,
                                end: 0,
                              ).animate(animation),
                              child: SlideTransition(
                                position: Tween<Offset>(
                                  begin: const Offset(0.035, 0.025),
                                  end: Offset.zero,
                                ).animate(animation),
                                child: child,
                              ),
                            ),
                          );
                        },
                        child: _DocumentPage(
                          key: ValueKey((_selectedId, _letter, _version)),
                          application: application,
                          letter: _letter,
                          text: _text(application),
                          version: _version,
                          fontFamily: _documentFont,
                          width: width,
                          onTap: _preview,
                        ),
                      ),
                    ],
                  ),
                ),
              );
            },
          ),
        ),
        const SizedBox(height: 8),
        Row(
          children: <Widget>[
            Expanded(
              child: Text(
                '${_letter ? 'Tailored letter' : 'Tailored resume'} · version $_version',
                style: Theme.of(context).textTheme.bodySmall,
              ),
            ),
            TextButton(
              onPressed: _draft.previous == null ? null : _restore,
              child: const Text('Restore previous'),
            ),
          ],
        ),
        if (_draft.lastChange.isNotEmpty)
          PaperCard(
            color: palette.stageTint(DossierStage.accepted),
            child: Text(
              _draft.lastChange,
              style: Theme.of(
                context,
              ).textTheme.bodySmall?.copyWith(color: palette.success),
            ),
          ),
        const SizedBox(height: 14),
        Row(
          children: <Widget>[
            Expanded(
              child: secondaryButton(
                context,
                'Preview',
                _preview,
                icon: Icons.zoom_in_outlined,
              ),
            ),
            const SizedBox(width: 10),
            Expanded(
              child: primaryButton(
                context,
                'Refine draft',
                _refine,
                icon: Icons.auto_awesome_outlined,
              ),
            ),
          ],
        ),
        const SizedBox(height: 10),
        SizedBox(
          width: double.infinity,
          child: secondaryButton(
            context,
            'Export PDF · live server',
            () => ScaffoldMessenger.of(context).showSnackBar(
              const SnackBar(
                content: Text(
                  'Demo mode: connect a Vitae server to render and export PDFs',
                ),
              ),
            ),
            icon: Icons.download_outlined,
          ),
        ),
        const SizedBox(height: 20),
        const SectionHeading(
          'Document typography',
          subtitle: 'Independent from app appearance',
        ),
        const SizedBox(height: 10),
        DropdownButtonFormField<String>(
          initialValue: _documentFont,
          selectedItemBuilder: (_) =>
              selectedFontLabels(dossierFonts, _documentFont),
          isExpanded: true,
          decoration: const InputDecoration(labelText: 'Document heading font'),
          items: dossierFonts
              .map(
                (font) => DropdownMenuItem<String>(
                  value: font.family,
                  child: Text(
                    font.label,
                    style: TextStyle(fontFamily: font.family),
                  ),
                ),
              )
              .toList(),
          onChanged: (value) =>
              setState(() => _documentFont = value ?? 'Newsreader'),
        ),
        const SizedBox(height: 12),
        Text(
          'Changing app fonts never changes this document theme or its exported PDF.',
          style: Theme.of(
            context,
          ).textTheme.bodySmall?.copyWith(color: palette.muted),
        ),
      ],
    );
  }
}

class _DocumentTab extends StatelessWidget {
  const _DocumentTab({
    required this.label,
    required this.selected,
    required this.onTap,
  });

  final String label;
  final bool selected;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final palette = DossierScope.of(context).palette;
    return Pressable(
      onTap: onTap,
      semanticLabel: label,
      color: selected ? palette.card : Colors.transparent,
      borderRadius: 8,
      minHeight: 42,
      padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 8),
      child: Text(
        label,
        style: Theme.of(context).textTheme.labelLarge?.copyWith(
          color: selected ? palette.ink : palette.muted,
        ),
      ),
    );
  }
}

class _DocumentPage extends StatelessWidget {
  const _DocumentPage({
    super.key,
    required this.application,
    required this.letter,
    required this.text,
    required this.version,
    required this.fontFamily,
    this.width = 280,
    this.onTap,
  });

  final ApplicationItem application;
  final bool letter;
  final String text;
  final int version;
  final String fontFamily;
  final double width;
  final VoidCallback? onTap;

  @override
  Widget build(BuildContext context) {
    final scope = DossierScope.of(context);
    final page = Container(
      width: width,
      height: 370,
      padding: const EdgeInsets.all(22),
      decoration: BoxDecoration(
        color: const Color(0xFFFFFEFA),
        border: Border.all(color: const Color(0x222B2A27)),
        borderRadius: BorderRadius.circular(3),
        boxShadow: <BoxShadow>[
          BoxShadow(
            color: Colors.black.withValues(alpha: 0.14),
            blurRadius: 18,
            offset: const Offset(0, 7),
          ),
        ],
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: <Widget>[
          Text(
            'Jane Doe',
            style: TextStyle(
              fontFamily: fontFamily,
              fontSize: 25,
              color: const Color(0xFF252320),
            ),
          ),
          const SizedBox(height: 3),
          Text(
            'Senior Product Designer',
            style: TextStyle(
              fontFamily: scope.settings.bodyFont,
              fontSize: 10,
              color: const Color(0xFF69655D),
            ),
          ),
          const Divider(height: 22, color: Color(0xFF2B2A27)),
          Expanded(
            child: SingleChildScrollView(
              physics: const NeverScrollableScrollPhysics(),
              child: Text(
                text,
                style: TextStyle(
                  fontFamily: scope.settings.bodyFont,
                  fontSize: 10.5,
                  height: 1.5,
                  color: const Color(0xFF2B2A27),
                ),
              ),
            ),
          ),
          const SizedBox(height: 8),
          Text(
            '${letter ? 'Cover letter' : 'Resume'} · v$version',
            style: TextStyle(
              fontFamily: scope.settings.bodyFont,
              fontSize: 8,
              color: const Color(0xFF69655D),
            ),
          ),
        ],
      ),
    );
    return Semantics(
      label: '${letter ? 'Cover letter' : 'Resume'} for ${application.company}',
      button: onTap != null,
      child: GestureDetector(onTap: onTap, child: page),
    );
  }
}

class _RefinementSheet extends StatefulWidget {
  const _RefinementSheet({required this.onApply});

  final ValueChanged<String> onApply;

  @override
  State<_RefinementSheet> createState() => _RefinementSheetState();
}

class _RefinementSheetState extends State<_RefinementSheet> {
  final _controller = TextEditingController(
    text: 'Lead with my work at Northwind Logistics.',
  );

  @override
  void dispose() {
    _controller.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: <Widget>[
        Text('Refine draft', style: Theme.of(context).textTheme.headlineMedium),
        const SizedBox(height: 6),
        Text(
          'Describe the change you want to preview. Demo edits are local and reversible.',
          style: Theme.of(context).textTheme.bodySmall,
        ),
        const SizedBox(height: 16),
        TextField(
          controller: _controller,
          minLines: 4,
          maxLines: 7,
          decoration: const InputDecoration(labelText: 'Requested change'),
        ),
        const SizedBox(height: 18),
        SizedBox(
          width: double.infinity,
          child: primaryButton(context, 'Preview example edit', () {
            widget.onApply(_controller.text);
            Navigator.pop(context);
          }, icon: Icons.auto_awesome_outlined),
        ),
      ],
    );
  }
}
