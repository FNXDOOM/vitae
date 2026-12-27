import 'package:flutter/material.dart';

class PendingProfileTranslationTile extends StatelessWidget {
  const PendingProfileTranslationTile({
    super.key,
    required this.language,
    required this.status,
    required this.busy,
    required this.onCheck,
    required this.onContinue,
  });

  final String language, status;
  final bool busy;
  final VoidCallback onCheck, onContinue;

  @override
  Widget build(BuildContext context) {
    final colors = Theme.of(context).colorScheme;
    final uncertain = status == 'UNKNOWN' || status == 'FAILED';
    final done = status == 'DONE';
    final description = switch (status) {
      'QUEUED' =>
        'The translated copy is queued. It continues independently while you wait.',
      'RUNNING' =>
        'Translation is in progress. Check again when you are ready.',
      'DONE' =>
        'Translation is complete. Review the translated profile before using it.',
      'FAILED' =>
        'Translation stopped before provider work began. Automatic retry is disabled. The copy is retained for your review.',
      _ =>
        'This translation has an unknown outcome. Automatic retry is disabled. Review the copy and original operation before starting another request.',
    };
    return Card(
      color: uncertain ? colors.errorContainer : null,
      child: Padding(
        padding: const EdgeInsets.all(16),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Text(
              'Translate into $language',
              style: Theme.of(context).textTheme.titleMedium,
            ),
            const SizedBox(height: 8),
            Text(description),
            const SizedBox(height: 12),
            if (done)
              FilledButton(
                key: const ValueKey('profile-translation-continue'),
                onPressed: onContinue,
                child: const Text('Continue to translated profile'),
              )
            else
              OutlinedButton.icon(
                key: const ValueKey('profile-translation-check'),
                onPressed: busy ? null : onCheck,
                icon: const Icon(Icons.refresh),
                label: const Text('Check translation status'),
              ),
          ],
        ),
      ),
    );
  }
}
