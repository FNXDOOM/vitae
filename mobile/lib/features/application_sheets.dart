import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import '../data/demo_data.dart';
import '../design/tokens.dart';
import '../design/widgets.dart';

Future<void> showApplicationDetail(
  BuildContext context,
  DemoRepository repository,
  String applicationId,
) {
  return showDossierSheet<void>(
    context,
    ApplicationDetailSheet(
      repository: repository,
      applicationId: applicationId,
    ),
  );
}

class ApplicationDetailSheet extends StatefulWidget {
  const ApplicationDetailSheet({
    super.key,
    required this.repository,
    required this.applicationId,
  });

  final DemoRepository repository;
  final String applicationId;

  @override
  State<ApplicationDetailSheet> createState() => _ApplicationDetailSheetState();
}

class _ApplicationDetailSheetState extends State<ApplicationDetailSheet> {
  late final TextEditingController _notesController;

  @override
  void initState() {
    super.initState();
    final application = widget.repository.applicationById(widget.applicationId);
    _notesController = TextEditingController(text: application?.notes ?? '');
  }

  @override
  void dispose() {
    _notesController.dispose();
    super.dispose();
  }

  void _showDocument(
    BuildContext context,
    ApplicationItem application,
    bool letter,
  ) {
    final scope = DossierScope.of(context);
    showDossierSheet<void>(
      context,
      Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: <Widget>[
          Text(
            letter ? 'Cover letter' : 'Tailored resume',
            style: Theme.of(context).textTheme.headlineMedium,
          ),
          const SizedBox(height: 4),
          Text(
            '${application.company} · version ${application.version}',
            style: Theme.of(context).textTheme.bodySmall,
          ),
          const SizedBox(height: 18),
          Center(
            child: Container(
              width: 260,
              height: 340,
              padding: const EdgeInsets.all(24),
              decoration: BoxDecoration(
                color: const Color(0xFFFFFEFA),
                border: Border.all(color: const Color(0x222B2A27)),
                boxShadow: <BoxShadow>[
                  BoxShadow(
                    color: Colors.black.withValues(alpha: 0.12),
                    blurRadius: 20,
                    offset: const Offset(0, 8),
                  ),
                ],
              ),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: <Widget>[
                  Text(
                    'Jane Doe',
                    style: TextStyle(
                      fontFamily: scope.settings.headingFont,
                      fontSize: 25,
                      color: const Color(0xFF252320),
                    ),
                  ),
                  Text(
                    'Senior Product Designer',
                    style: TextStyle(
                      fontFamily: scope.settings.bodyFont,
                      fontSize: 11,
                      color: const Color(0xFF69655D),
                    ),
                  ),
                  const Divider(height: 25, color: Color(0xFF2B2A27)),
                  Text(
                    letter
                        ? 'Dear ${application.company} team,\n\nI design tools that make complex work easier to navigate. I would welcome the chance to discuss this role.\n\nBest regards,\nJane Doe'
                        : 'EXPERIENCE\n\nNorthwind Logistics\nSenior Product Designer\n\nFieldnote\nProduct Designer\n\nSKILLS\n\nPrototyping · Research · Design systems',
                    style: TextStyle(
                      fontFamily: scope.settings.bodyFont,
                      fontSize: 12,
                      height: 1.55,
                      color: const Color(0xFF2B2A27),
                    ),
                  ),
                ],
              ),
            ),
          ),
          const SizedBox(height: 16),
          Text(
            'Demo preview only. PDF rendering and export use the Vitae server in live mode.',
            style: Theme.of(context).textTheme.bodySmall,
          ),
          const SizedBox(height: 14),
          primaryButton(context, 'Close preview', () => Navigator.pop(context)),
        ],
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    return AnimatedBuilder(
      animation: widget.repository,
      builder: (context, child) {
        final application = widget.repository.applicationById(
          widget.applicationId,
        );
        if (application == null) {
          return const EmptyState(
            title: 'Application unavailable',
            message: 'It may have been removed on another device.',
          );
        }
        final palette = DossierScope.of(context).palette;
        final interviewAt = application.interviewAt;
        return Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: <Widget>[
            Row(
              children: <Widget>[
                Expanded(child: StageBadge(application.stage, filled: true)),
                IconButton(
                  onPressed: () => Navigator.pop(context),
                  icon: const Icon(Icons.close),
                  tooltip: 'Close',
                ),
              ],
            ),
            const SizedBox(height: 8),
            Text(
              application.company,
              style: Theme.of(context).textTheme.displaySmall,
            ),
            const SizedBox(height: 5),
            Text(
              application.role,
              style: Theme.of(
                context,
              ).textTheme.titleMedium?.copyWith(color: palette.muted),
            ),
            const SizedBox(height: 14),
            Wrap(
              spacing: 8,
              runSpacing: 8,
              children: <Widget>[
                _MetaChip(
                  icon: Icons.place_outlined,
                  label: application.location,
                ),
                _MetaChip(icon: Icons.work_outline, label: application.mode),
                if (application.salary.isNotEmpty)
                  _MetaChip(
                    icon: Icons.payments_outlined,
                    label: application.salary,
                  ),
                if (application.matchScore != null)
                  _MetaChip(
                    icon: Icons.bolt_outlined,
                    label: '${application.matchScore}% profile match',
                  ),
              ],
            ),
            if (interviewAt != null) ...<Widget>[
              const SizedBox(height: 20),
              PaperCard(
                color: palette.stageTint(DossierStage.interview),
                borderColor: palette
                    .stageColor(DossierStage.interview)
                    .withValues(alpha: 0.35),
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: <Widget>[
                    StageBadge(DossierStage.interview, filled: true),
                    const SizedBox(height: 10),
                    Text(
                      '${formatLongDate(interviewAt)} · ${formatClock(interviewAt)}',
                      style: Theme.of(context).textTheme.titleMedium,
                    ),
                    const SizedBox(height: 4),
                    Text(
                      '${application.interviewMinutes} min · ${application.interviewPlace}',
                      style: Theme.of(context).textTheme.bodySmall,
                    ),
                    if (application.interviewPeople.isNotEmpty)
                      Text(
                        'With ${application.interviewPeople}',
                        style: Theme.of(context).textTheme.bodySmall,
                      ),
                    const SizedBox(height: 12),
                    secondaryButton(context, 'Edit interview', () {
                      Navigator.pop(context);
                      showInterviewEditor(
                        context,
                        widget.repository,
                        application.id,
                      );
                    }),
                  ],
                ),
              ),
            ],
            const SizedBox(height: 22),
            const SectionHeading('Posting'),
            const SizedBox(height: 9),
            Text(
              application.postingText.isEmpty
                  ? 'No posting text was saved for this tracked application.'
                  : application.postingText,
              style: Theme.of(context).textTheme.bodyMedium?.copyWith(
                color: palette.document,
                height: 1.6,
              ),
            ),
            const SizedBox(height: 22),
            const SectionHeading('Private notes'),
            const SizedBox(height: 9),
            TextField(
              controller: _notesController,
              minLines: 3,
              maxLines: 6,
              decoration: const InputDecoration(
                hintText: 'Only you can see these notes',
              ),
            ),
            Align(
              alignment: Alignment.centerRight,
              child: TextButton(
                onPressed: () {
                  widget.repository.updateNotes(
                    application.id,
                    _notesController.text,
                  );
                  ScaffoldMessenger.of(context).showSnackBar(
                    const SnackBar(content: Text('Notes saved in demo data')),
                  );
                },
                child: const Text('Save notes'),
              ),
            ),
            const SizedBox(height: 12),
            const SectionHeading('Documents'),
            const SizedBox(height: 10),
            Row(
              children: <Widget>[
                Expanded(
                  child: secondaryButton(
                    context,
                    'Resume',
                    () => _showDocument(context, application, false),
                    icon: Icons.description_outlined,
                  ),
                ),
                const SizedBox(width: 10),
                Expanded(
                  child: secondaryButton(
                    context,
                    'Cover letter',
                    () => _showDocument(context, application, true),
                    icon: Icons.mail_outline,
                  ),
                ),
              ],
            ),
            const SizedBox(height: 22),
            const SectionHeading(
              'Change stage',
              subtitle: 'The same history is shared with every screen',
            ),
            const SizedBox(height: 10),
            Wrap(
              spacing: 8,
              runSpacing: 8,
              children: DossierStage.values.map((stage) {
                final selected = application.stage == stage;
                return ChoiceChip(
                  label: Text(stage.label),
                  selected: selected,
                  showCheckmark: false,
                  selectedColor: palette.stageTint(stage),
                  side: BorderSide(
                    color: selected
                        ? palette.stageColor(stage)
                        : palette.lineField,
                  ),
                  onSelected: (_) {
                    if (selected) return;
                    HapticFeedback.selectionClick();
                    widget.repository.moveApplication(application.id, stage);
                    ScaffoldMessenger.of(context).showSnackBar(
                      SnackBar(
                        content: Text('Moved to ${stage.label} · demo data'),
                      ),
                    );
                  },
                );
              }).toList(),
            ),
          ],
        );
      },
    );
  }
}

class _MetaChip extends StatelessWidget {
  const _MetaChip({required this.icon, required this.label});

  final IconData icon;
  final String label;

  @override
  Widget build(BuildContext context) {
    final palette = DossierScope.of(context).palette;
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 9, vertical: 7),
      decoration: BoxDecoration(
        color: palette.track,
        borderRadius: BorderRadius.circular(7),
      ),
      child: Row(
        mainAxisSize: MainAxisSize.min,
        children: <Widget>[
          Icon(icon, size: 14, color: palette.muted),
          const SizedBox(width: 5),
          Flexible(
            child: Text(
              label,
              style: Theme.of(context).textTheme.bodySmall,
              overflow: TextOverflow.ellipsis,
            ),
          ),
        ],
      ),
    );
  }
}

Future<String?> showNewApplication(
  BuildContext context,
  DemoRepository repository, {
  JobPost? initialJob,
}) {
  return showDossierSheet<String>(
    context,
    NewApplicationSheet(repository: repository, initialJob: initialJob),
  );
}

class NewApplicationSheet extends StatefulWidget {
  const NewApplicationSheet({
    super.key,
    required this.repository,
    this.initialJob,
  });

  final DemoRepository repository;
  final JobPost? initialJob;

  @override
  State<NewApplicationSheet> createState() => _NewApplicationSheetState();
}

class _NewApplicationSheetState extends State<NewApplicationSheet> {
  late final TextEditingController _companyController;
  late final TextEditingController _roleController;
  late final TextEditingController _postingController;
  DossierStage _stage = DossierStage.draft;
  bool _justTrack = true;
  String? _error;

  @override
  void initState() {
    super.initState();
    final job = widget.initialJob;
    _companyController = TextEditingController(text: job?.company ?? '');
    _roleController = TextEditingController(text: job?.role ?? '');
    _postingController = TextEditingController(text: job?.matchSummary ?? '');
    _justTrack = job == null;
  }

  @override
  void dispose() {
    _companyController.dispose();
    _roleController.dispose();
    _postingController.dispose();
    super.dispose();
  }

  void _save() {
    if (_companyController.text.trim().isEmpty ||
        _roleController.text.trim().isEmpty) {
      setState(() => _error = 'Add both a company and a role.');
      return;
    }
    final id = widget.repository.addApplication(
      company: _companyController.text,
      role: _roleController.text,
      stage: _stage,
    );
    HapticFeedback.lightImpact();
    Navigator.pop(context, id);
  }

  @override
  Widget build(BuildContext context) {
    final palette = DossierScope.of(context).palette;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: <Widget>[
        Row(
          children: <Widget>[
            Expanded(
              child: Text(
                'New application',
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
        Text(
          'Start with a posting, or just track the role.',
          style: Theme.of(
            context,
          ).textTheme.bodyMedium?.copyWith(color: palette.muted),
        ),
        const SizedBox(height: 18),
        TextField(
          controller: _companyController,
          decoration: const InputDecoration(
            labelText: 'Company',
            hintText: 'Northstar Health',
          ),
          textInputAction: TextInputAction.next,
        ),
        const SizedBox(height: 12),
        TextField(
          controller: _roleController,
          decoration: const InputDecoration(
            labelText: 'Position',
            hintText: 'Lead Product Designer',
          ),
          textInputAction: TextInputAction.next,
        ),
        const SizedBox(height: 12),
        TextField(
          controller: _postingController,
          minLines: 3,
          maxLines: 5,
          decoration: const InputDecoration(
            labelText: 'Posting (optional)',
            hintText: 'Paste the vacancy text for a tailored draft',
          ),
        ),
        const SizedBox(height: 8),
        SwitchListTile(
          contentPadding: EdgeInsets.zero,
          title: const Text('Just track it'),
          subtitle: Text(
            'No documents or AI generation',
            style: Theme.of(context).textTheme.bodySmall,
          ),
          value: _justTrack,
          onChanged: (value) => setState(() => _justTrack = value),
        ),
        if (!_justTrack)
          Container(
            width: double.infinity,
            padding: const EdgeInsets.all(12),
            margin: const EdgeInsets.only(bottom: 12),
            decoration: BoxDecoration(
              color: palette.warningSurface,
              borderRadius: BorderRadius.circular(8),
            ),
            child: Text(
              'Demo mode keeps document generation simulated. Connect a live server to use AI drafting.',
              style: Theme.of(
                context,
              ).textTheme.bodySmall?.copyWith(color: palette.warning),
            ),
          ),
        const SizedBox(height: 8),
        Text('Starting stage', style: Theme.of(context).textTheme.labelLarge),
        const SizedBox(height: 8),
        Wrap(
          spacing: 8,
          children:
              <DossierStage>[
                DossierStage.draft,
                DossierStage.sent,
                DossierStage.screening,
                DossierStage.interview,
              ].map((stage) {
                return ChoiceChip(
                  label: Text(stage.label),
                  selected: _stage == stage,
                  showCheckmark: false,
                  selectedColor: palette.stageTint(stage),
                  onSelected: (_) => setState(() => _stage = stage),
                );
              }).toList(),
        ),
        if (_error != null) ...<Widget>[
          const SizedBox(height: 12),
          Text(
            _error!,
            style: Theme.of(
              context,
            ).textTheme.bodySmall?.copyWith(color: palette.danger),
          ),
        ],
        const SizedBox(height: 20),
        SizedBox(
          width: double.infinity,
          child: primaryButton(
            context,
            _justTrack ? 'Add to Track' : 'Create demo draft',
            _save,
            icon: Icons.add,
          ),
        ),
      ],
    );
  }
}

Future<void> showInterviewEditor(
  BuildContext context,
  DemoRepository repository,
  String applicationId,
) {
  return showDossierSheet<void>(
    context,
    InterviewEditorSheet(repository: repository, applicationId: applicationId),
  );
}

class InterviewEditorSheet extends StatefulWidget {
  const InterviewEditorSheet({
    super.key,
    required this.repository,
    required this.applicationId,
  });

  final DemoRepository repository;
  final String applicationId;

  @override
  State<InterviewEditorSheet> createState() => _InterviewEditorSheetState();
}

class _InterviewEditorSheetState extends State<InterviewEditorSheet> {
  late DateTime _date;
  late TimeOfDay _time;
  late int _minutes;
  late final TextEditingController _placeController;
  late final TextEditingController _peopleController;

  @override
  void initState() {
    super.initState();
    final application = widget.repository.applicationById(widget.applicationId);
    final initial =
        application?.interviewAt ??
        widget.repository.today.add(const Duration(days: 1, hours: 10));
    _date = dayOnly(initial);
    _time = TimeOfDay(hour: initial.hour, minute: initial.minute);
    _minutes = application?.interviewMinutes ?? 45;
    _placeController = TextEditingController(
      text: application?.interviewPlace ?? '',
    );
    _peopleController = TextEditingController(
      text: application?.interviewPeople ?? '',
    );
  }

  @override
  void dispose() {
    _placeController.dispose();
    _peopleController.dispose();
    super.dispose();
  }

  DateTime get _at =>
      _date.add(Duration(hours: _time.hour, minutes: _time.minute));

  Future<void> _pickDate() async {
    final picked = await showDatePicker(
      context: context,
      initialDate: _date,
      firstDate: DateTime(2020),
      lastDate: DateTime(2035),
    );
    if (picked == null || !mounted) return;
    setState(() => _date = dayOnly(picked));
  }

  Future<void> _pickTime() async {
    final picked = await showTimePicker(context: context, initialTime: _time);
    if (picked == null || !mounted) return;
    setState(() => _time = picked);
  }

  @override
  Widget build(BuildContext context) {
    final application = widget.repository.applicationById(widget.applicationId);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: <Widget>[
        Text(
          'Edit interview',
          style: Theme.of(context).textTheme.headlineMedium,
        ),
        const SizedBox(height: 4),
        Text(
          application?.company ?? 'Application',
          style: Theme.of(context).textTheme.bodySmall,
        ),
        const SizedBox(height: 18),
        Row(
          children: <Widget>[
            Expanded(
              child: secondaryButton(
                context,
                formatShortDate(_date),
                _pickDate,
                icon: Icons.event_outlined,
              ),
            ),
            const SizedBox(width: 10),
            Expanded(
              child: secondaryButton(
                context,
                _time.format(context),
                _pickTime,
                icon: Icons.schedule_outlined,
              ),
            ),
          ],
        ),
        const SizedBox(height: 14),
        TextField(
          controller: _placeController,
          decoration: const InputDecoration(labelText: 'Place or link'),
        ),
        const SizedBox(height: 12),
        TextField(
          controller: _peopleController,
          decoration: const InputDecoration(labelText: 'People'),
        ),
        const SizedBox(height: 12),
        DropdownButtonFormField<int>(
          initialValue: _minutes,
          isExpanded: true,
          decoration: const InputDecoration(labelText: 'Duration'),
          items: <int>[15, 30, 45, 60, 90]
              .map(
                (minutes) => DropdownMenuItem<int>(
                  value: minutes,
                  child: Text('$minutes minutes'),
                ),
              )
              .toList(),
          onChanged: (value) => setState(() => _minutes = value ?? 45),
        ),
        const SizedBox(height: 20),
        SizedBox(
          width: double.infinity,
          child: primaryButton(context, 'Save interview', () {
            widget.repository.updateInterview(
              applicationId: widget.applicationId,
              at: _at,
              minutes: _minutes,
              place: _placeController.text,
              people: _peopleController.text,
            );
            HapticFeedback.selectionClick();
            Navigator.pop(context);
          }),
        ),
      ],
    );
  }
}
