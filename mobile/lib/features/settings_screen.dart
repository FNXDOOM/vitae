import 'dart:async';

import 'package:flutter/foundation.dart';
import 'package:flutter/material.dart';

import '../design/tokens.dart';
import '../design/widgets.dart';
import 'live_screen.dart';

class SettingsScreen extends StatefulWidget {
  const SettingsScreen({super.key, this.appearanceOnly = false});

  final bool appearanceOnly;

  @override
  State<SettingsScreen> createState() => _SettingsScreenState();
}

class _SettingsScreenState extends State<SettingsScreen> {
  late AppearanceSettings _draft;
  late AppearanceSettings _original;

  bool _initialized = false;
  bool _saving = false;

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    if (_initialized) return;
    _initialized = true;
    final settings = DossierScope.of(context).settings;
    _draft = settings;
    _original = settings;
  }

  void _apply() {
    unawaited(
      DossierScope.of(context).controller.update(_draft, persist: false),
    );
  }

  void _change(AppearanceSettings value) {
    setState(() => _draft = value);
    _apply();
  }

  Future<void> _save() async {
    if (_saving) return;
    setState(() => _saving = true);
    await DossierScope.of(context).controller.update(_draft);
    if (!mounted) return;
    Navigator.pop(context);
  }

  void _cancel() {
    Navigator.pop(context);
  }

  Widget _fontField(
    String label,
    String value,
    ValueChanged<String> onChanged, {
    bool note = false,
  }) {
    final fonts = note
        ? <FontOption>[...dossierFonts, const FontOption('Caveat', 'Caveat')]
        : dossierFonts;
    return DropdownButtonFormField<String>(
      initialValue: value,
      selectedItemBuilder: (_) => selectedFontLabels(fonts, value),
      isExpanded: true,
      decoration: InputDecoration(labelText: label),
      items: fonts
          .map(
            (font) => DropdownMenuItem<String>(
              value: font.family,
              child: Row(
                children: <Widget>[
                  Text(
                    'Aa',
                    style: TextStyle(fontFamily: font.family, fontSize: 19),
                  ),
                  const SizedBox(width: 12),
                  Expanded(
                    child: Text(font.label, overflow: TextOverflow.ellipsis),
                  ),
                ],
              ),
            ),
          )
          .toList(),
      onChanged: (value) {
        if (value != null) onChanged(value);
      },
    );
  }

  @override
  Widget build(BuildContext context) {
    final scope = DossierScope.of(context);
    final palette = scope.palette;
    return PopScope<void>(
      canPop: !_saving,
      onPopInvokedWithResult: (didPop, _) {
        if (didPop && !_saving) {
          unawaited(scope.controller.update(_original, persist: false));
        }
      },
      child: AbsorbPointer(
        absorbing: _saving,
        child: Scaffold(
          backgroundColor: palette.surface,
          appBar: AppBar(
            title: Text(
              widget.appearanceOnly ? 'App appearance' : 'Profile & settings',
            ),
            leading: IconButton(
              onPressed: _cancel,
              icon: const Icon(Icons.close),
              tooltip: 'Cancel changes',
            ),
            actions: <Widget>[
              TextButton(onPressed: _save, child: const Text('Save')),
            ],
          ),
          body: ListView(
            padding: const EdgeInsets.fromLTRB(20, 8, 20, 32),
            children: <Widget>[
              if (!widget.appearanceOnly) ...[
                Entrance(
                  child: PaperCard(
                    child: Row(
                      children: <Widget>[
                        CircleAvatar(
                          radius: 28,
                          backgroundColor: palette.primary,
                          child: Text(
                            'JD',
                            style: TextStyle(
                              color: palette.onPrimary,
                              fontFamily: scope.settings.headingFont,
                              fontSize: 20,
                            ),
                          ),
                        ),
                        const SizedBox(width: 14),
                        Expanded(
                          child: Column(
                            crossAxisAlignment: CrossAxisAlignment.start,
                            children: <Widget>[
                              Text(
                                'Jane Doe',
                                style: Theme.of(
                                  context,
                                ).textTheme.headlineSmall,
                              ),
                              Text(
                                'Senior Product Designer',
                                style: Theme.of(context).textTheme.bodySmall,
                              ),
                            ],
                          ),
                        ),
                        const DemoBanner(compact: true),
                      ],
                    ),
                  ),
                ),
                const SizedBox(height: 22),
                const SectionHeading(
                  'Connection',
                  subtitle: 'Demo data is separate from your live Vitae server',
                ),
                const SizedBox(height: 10),
                PaperCard(
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: <Widget>[
                      if (kIsWeb)
                        const Text(
                          'Use the Android or iOS app to pair a phone.',
                        )
                      else
                        SizedBox(
                          width: double.infinity,
                          child: secondaryButton(
                            context,
                            'Open live applications',
                            () {
                              Navigator.of(context).push(
                                MaterialPageRoute<void>(
                                  builder: (_) => const LiveScreen(),
                                ),
                              );
                            },
                            icon: Icons.cloud_upload_outlined,
                          ),
                        ),
                      const SizedBox(height: 10),
                      Text(
                        'AI keys, Google credentials and private documents stay on the server in the live architecture.',
                        style: Theme.of(
                          context,
                        ).textTheme.bodySmall?.copyWith(color: palette.muted),
                      ),
                    ],
                  ),
                ),
                const SizedBox(height: 24),
              ],
              const SectionHeading(
                'Appearance',
                subtitle: 'Preview changes before saving',
              ),
              const SizedBox(height: 12),
              Text('Theme', style: Theme.of(context).textTheme.labelLarge),
              const SizedBox(height: 8),
              Wrap(
                spacing: 8,
                children: DossierThemeMode.values.map((mode) {
                  final label = mode == DossierThemeMode.system
                      ? 'System'
                      : mode == DossierThemeMode.light
                      ? 'Light'
                      : 'Dark';
                  return ChoiceChip(
                    label: Text(label),
                    selected: _draft.themeMode == mode,
                    showCheckmark: false,
                    onSelected: (_) =>
                        _change(_draft.copyWith(themeMode: mode)),
                  );
                }).toList(),
              ),
              const SizedBox(height: 16),
              _fontField(
                'Heading font',
                _draft.headingFont,
                (value) => _change(_draft.copyWith(headingFont: value)),
              ),
              const SizedBox(height: 12),
              _fontField(
                'Body font',
                _draft.bodyFont,
                (value) => _change(_draft.copyWith(bodyFont: value)),
              ),
              const SizedBox(height: 12),
              _fontField(
                'Daily note font',
                _draft.noteFont,
                (value) => _change(_draft.copyWith(noteFont: value)),
                note: true,
              ),
              SwitchListTile(
                contentPadding: EdgeInsets.zero,
                title: const Text('Heavier text'),
                subtitle: const Text(
                  'Applies to the app only. Exported documents keep their fonts.',
                ),
                value: _draft.heavierText,
                onChanged: (value) =>
                    _change(_draft.copyWith(heavierText: value)),
              ),
              const SizedBox(height: 18),
              PaperCard(
                color: palette.paper,
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: <Widget>[
                    Text(
                      'LIVE PREVIEW',
                      style: Theme.of(context).textTheme.labelSmall,
                    ),
                    const SizedBox(height: 12),
                    Text(
                      widget.appearanceOnly
                          ? 'Your next interview'
                          : 'Good evening, Jane',
                      style: TextStyle(
                        fontFamily: _draft.headingFont,
                        fontWeight: _draft.heavierText
                            ? FontWeight.w600
                            : FontWeight.w400,
                        fontSize: 28,
                        color: palette.ink,
                        height: 1.1,
                      ),
                    ),
                    const SizedBox(height: 8),
                    Text(
                      widget.appearanceOnly
                          ? 'Review your notes and resume'
                          : 'Northstar Health · Lead Product Designer',
                      style: TextStyle(
                        fontFamily: _draft.bodyFont,
                        fontWeight: _draft.heavierText
                            ? FontWeight.w600
                            : FontWeight.w400,
                        fontSize: 14,
                        color: palette.muted,
                      ),
                    ),
                    const SizedBox(height: 12),
                    Text(
                      'One kind step at a time.',
                      style: TextStyle(
                        fontFamily: _draft.noteFont,
                        fontSize: 23,
                        color: palette.note,
                      ),
                    ),
                    const SizedBox(height: 14),
                    Container(
                      padding: const EdgeInsets.symmetric(
                        horizontal: 16,
                        vertical: 12,
                      ),
                      decoration: BoxDecoration(
                        color: palette.primary,
                        borderRadius: BorderRadius.circular(8),
                      ),
                      child: Text(
                        'New application',
                        style: TextStyle(
                          fontFamily: _draft.bodyFont,
                          color: palette.onPrimary,
                          fontWeight: FontWeight.w600,
                        ),
                      ),
                    ),
                  ],
                ),
              ),
              const SizedBox(height: 18),
              Row(
                children: <Widget>[
                  Expanded(
                    child: Text(
                      'Text size',
                      style: Theme.of(context).textTheme.labelLarge,
                    ),
                  ),
                  Text(
                    '${(_draft.textScale * 100).round()}%',
                    style: Theme.of(context).textTheme.bodySmall,
                  ),
                ],
              ),
              Slider(
                value: _draft.textScale,
                min: 0.9,
                max: 1.3,
                divisions: 8,
                label: '${(_draft.textScale * 100).round()}%',
                onChanged: (value) =>
                    _change(_draft.copyWith(textScale: value)),
              ),
              SwitchListTile(
                contentPadding: EdgeInsets.zero,
                title: const Text('Reduce motion'),
                subtitle: Text(
                  'System reduced-motion is always respected',
                  style: Theme.of(context).textTheme.bodySmall,
                ),
                value: _draft.reduceMotion,
                onChanged: (value) =>
                    _change(_draft.copyWith(reduceMotion: value)),
              ),
              SwitchListTile(
                contentPadding: EdgeInsets.zero,
                title: const Text('Show daily note'),
                subtitle: Text(
                  'Handwritten encouragement on Daybook',
                  style: Theme.of(context).textTheme.bodySmall,
                ),
                value: _draft.showDailyNote,
                onChanged: (value) =>
                    _change(_draft.copyWith(showDailyNote: value)),
              ),
              const SizedBox(height: 12),
              Row(
                children: <Widget>[
                  Expanded(
                    child: secondaryButton(
                      context,
                      'Restore defaults',
                      () => _change(const AppearanceSettings()),
                    ),
                  ),
                  const SizedBox(width: 10),
                  Expanded(
                    child: primaryButton(context, 'Save changes', _save),
                  ),
                ],
              ),
              const SizedBox(height: 10),
              Center(
                child: TextButton(
                  onPressed: _cancel,
                  child: const Text('Cancel and discard preview'),
                ),
              ),
              const SizedBox(height: 24),
              const SectionHeading('About'),
              const SizedBox(height: 8),
              Text(
                'Vitae Mobile · Based on Dossier · AGPL-3.0-only · No warranty',
                style: Theme.of(context).textTheme.bodyMedium,
              ),
              const SizedBox(height: 6),
              Text(
                'Vitae icons · fonts under the SIL Open Font License. Licence files are bundled in assets/fonts/licenses.',
                style: Theme.of(
                  context,
                ).textTheme.bodySmall?.copyWith(color: palette.muted),
              ),
              const SizedBox(height: 6),
              Text(
                'Use the code button in Live applications to download the connected server’s source for free.',
                style: Theme.of(
                  context,
                ).textTheme.bodySmall?.copyWith(color: palette.muted),
              ),
            ],
          ),
        ),
      ),
    );
  }
}
