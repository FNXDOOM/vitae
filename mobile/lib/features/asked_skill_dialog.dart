import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

class AskedSkillAnswer {
  const AskedSkillAnswer({required this.roleId, required this.did});

  final String? roleId;
  final String did;
}

class AskedSkillDialog extends StatefulWidget {
  const AskedSkillDialog({
    super.key,
    required this.skill,
    required this.roles,
    this.initialRoleId,
  });

  final String skill;
  final Map<String, String> roles;
  final String? initialRoleId;

  @override
  State<AskedSkillDialog> createState() => _AskedSkillDialogState();
}

enum _ProfileChoice { only }

class _AskedSkillDialogState extends State<AskedSkillDialog> {
  final TextEditingController _didController = TextEditingController();
  final _drafts = <String, String>{};
  late String? _roleId = widget.initialRoleId;

  @override
  void dispose() {
    _didController.dispose();
    super.dispose();
  }

  void _select(Object? choice) {
    if (_roleId case final id?) _drafts[id] = _didController.text;
    final next = choice is String ? choice : null;
    _didController.text = _drafts[next] ?? '';
    setState(() => _roleId = next);
  }

  void _addSkill() {
    Navigator.of(context).pop<AskedSkillAnswer>(
      AskedSkillAnswer(
        roleId: _roleId,
        did: _roleId == null ? '' : _didController.text.trim(),
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    return AlertDialog(
      constraints: const BoxConstraints(maxWidth: 560),
      scrollable: true,
      title: const Text('Add skill'),
      content: Column(
        mainAxisSize: MainAxisSize.min,
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Text(widget.skill, style: Theme.of(context).textTheme.titleMedium),
          const SizedBox(height: 8),
          const Text(
            'Choose where you used this skill, or add it to your profile only.',
          ),
          const SizedBox(height: 8),
          RadioGroup<Object>(
            groupValue: _roleId ?? _ProfileChoice.only,
            onChanged: _select,
            child: Column(
              mainAxisSize: MainAxisSize.min,
              children: [
                const RadioListTile<Object>(
                  key: ValueKey('asked-skill-profile'),
                  contentPadding: EdgeInsets.zero,
                  controlAffinity: ListTileControlAffinity.leading,
                  title: Text('Profile only'),
                  value: _ProfileChoice.only,
                ),
                for (final role in widget.roles.entries)
                  RadioListTile<Object>(
                    key: ValueKey('asked-skill-role-${role.key}'),
                    contentPadding: EdgeInsets.zero,
                    controlAffinity: ListTileControlAffinity.leading,
                    title: Text(role.value),
                    value: role.key,
                  ),
              ],
            ),
          ),
          if (_roleId != null) ...[
            const SizedBox(height: 8),
            TextField(
              key: const ValueKey('asked-skill-evidence'),
              controller: _didController,
              keyboardType: TextInputType.multiline,
              textInputAction: TextInputAction.newline,
              minLines: 3,
              maxLines: 5,
              inputFormatters: [_utf16Limit(500)],
              decoration: const InputDecoration(
                alignLabelWithHint: true,
                labelText: 'What did you do?',
                helperText: 'Optional · 500-character limit.',
              ),
            ),
          ],
        ],
      ),
      actions: [
        TextButton(
          key: const ValueKey('asked-skill-cancel'),
          onPressed: () => Navigator.of(context).pop<AskedSkillAnswer>(),
          child: const Text('Cancel'),
        ),
        FilledButton(
          key: const ValueKey('asked-skill-add'),
          onPressed: _addSkill,
          child: const Text('Add skill'),
        ),
      ],
    );
  }
}

TextInputFormatter _utf16Limit(int maxUnits) =>
    TextInputFormatter.withFunction((oldValue, newValue) {
      if (newValue.text.length <= maxUnits) return newValue;

      final text = _truncateUtf16(newValue.text, maxUnits);
      final offset = newValue.selection.extentOffset
          .clamp(0, text.length)
          .toInt();
      return TextEditingValue(
        text: text,
        selection: TextSelection.collapsed(offset: offset),
      );
    });

String _truncateUtf16(String value, int maxUnits) {
  var units = 0;
  var end = 0;
  for (final rune in value.runes) {
    final runeUnits = rune > 0xFFFF ? 2 : 1;
    if (units + runeUnits > maxUnits) break;
    units += runeUnits;
    end += runeUnits;
  }
  return value.substring(0, end);
}
