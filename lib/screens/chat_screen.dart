import 'package:collection/collection.dart';
import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import '../core/constants/theme.dart';
import '../core/utils/keyword.dart';
import '../models/message.dart';
import '../models/persona.dart';
import '../models/voice.dart';
import '../providers/chat_provider.dart';
import '../providers/voice_studio_provider.dart';
import '../services/persona_service.dart';
import '../widgets/chat_branch_tree.dart';
import '../widgets/chat_input_bar.dart';
import '../widgets/conversation_drawer.dart';
import '../widgets/message_bubble.dart';
import '../widgets/persona_picker.dart';
import '../widgets/speak_button.dart';
import 'beat_player_screen.dart';
import 'image_studio_screen.dart';
import 'music_studio_screen.dart';
import 'story_studio_screen.dart';
import 'voice_studio_screen.dart';
import '../l10n/l10n.dart';

class ChatScreen extends ConsumerStatefulWidget {
  const ChatScreen({super.key});

  @override
  ConsumerState<ChatScreen> createState() => _ChatScreenState();
}

class _ChatScreenState extends ConsumerState<ChatScreen> {
  final _scrollController = ScrollController();

  @override
  void initState() {
    super.initState();
    ref.listenManual(chatProvider, (prev, next) {
      final prevCount = prev?.active?.thread.length ?? 0;
      final nextCount = next.active?.thread.length ?? 0;
      if (nextCount > prevCount || next.isStreaming) {
        _scrollToBottom();
      }
      if (next.error != null && next.error != prev?.error) {
        ScaffoldMessenger.of(context).showSnackBar(
          SnackBar(
            content: Text(next.error!),
            backgroundColor: Colors.red[700],
            duration: const Duration(seconds: 10),
          ),
        );
        ref.read(chatProvider.notifier).clearError();
      }
    });
  }

  @override
  void dispose() {
    _scrollController.dispose();
    super.dispose();
  }

  void _scrollToBottom() {
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (_scrollController.hasClients) {
        _scrollController.animateTo(
          _scrollController.position.maxScrollExtent,
          duration: const Duration(milliseconds: 150),
          curve: Curves.easeOut,
        );
      }
    });
  }

  @override
  Widget build(BuildContext context) {
    final state = ref.watch(chatProvider);
    final messages = state.active?.thread ?? [];
    final personaId = state.active?.personaId;
    final personasAsync = ref.watch(personaListProvider);
    final activePersona = personasAsync.maybeWhen(
      data: (list) => _findPersona(list, personaId),
      orElse: () => null,
    );
    final title = _appBarTitle(state.active?.title, activePersona);
    final showPicker =
        state.active == null || (messages.isEmpty && personaId == null);
    final personaVoices = ref.watch(
      voiceStudioProvider.select((s) => s.personaVoices),
    );

    return Scaffold(
      drawer: const ConversationDrawer(),
      appBar: AppBar(
        title: Row(
          mainAxisSize: MainAxisSize.min,
          children: [
            if (activePersona != null) ...[
              Text(activePersona.emoji, style: const TextStyle(fontSize: 18)),
              const SizedBox(width: 8),
            ],
            Flexible(
              child: Text(title, maxLines: 1, overflow: TextOverflow.ellipsis),
            ),
          ],
        ),
        actions: [
          IconButton(
            icon: const Icon(Icons.auto_awesome_outlined),
            tooltip: context.l10n.tooltipImageStudio,
            onPressed: () => Navigator.of(context).push(
              MaterialPageRoute(builder: (_) => const ImageStudioScreen()),
            ),
          ),
          IconButton(
            icon: const Icon(Icons.music_note_outlined),
            tooltip: context.l10n.tooltipMusicStudio,
            onPressed: () => Navigator.of(context).push(
              MaterialPageRoute(builder: (_) => const MusicStudioScreen()),
            ),
          ),
          IconButton(
            icon: const Icon(Icons.record_voice_over_outlined),
            tooltip: context.l10n.tooltipVoiceStudio,
            onPressed: () => Navigator.of(context).push(
              MaterialPageRoute(builder: (_) => const VoiceStudioScreen()),
            ),
          ),
          IconButton(
            icon: const Icon(Icons.movie_filter_outlined),
            tooltip: context.l10n.tooltipStoryStudio,
            onPressed: () => Navigator.of(context).push(
              MaterialPageRoute(builder: (_) => const StoryStudioScreen()),
            ),
          ),
          IconButton(
            icon: const Icon(Icons.graphic_eq),
            tooltip: context.l10n.tooltipBeatPlayer,
            onPressed: () => Navigator.of(context).push(
              MaterialPageRoute(builder: (_) => const BeatPlayerScreen()),
            ),
          ),
          if (state.conversations.isNotEmpty)
            IconButton(
              icon: const Icon(Icons.add_comment_outlined),
              tooltip: context.l10n.newChat,
              onPressed: () =>
                  ref.read(chatProvider.notifier).newConversation(),
            ),
        ],
      ),
      body: Column(
        children: [
          if (!showPicker) const ChatBranchTree(),
          Expanded(
            child: showPicker
                ? const PersonaPicker()
                : ListView.builder(
                    // Scrolling the conversation is reading, not typing.
                    keyboardDismissBehavior:
                        ScrollViewKeyboardDismissBehavior.onDrag,
                    controller: _scrollController,
                    padding: const EdgeInsets.symmetric(vertical: 12),
                    itemCount: messages.length,
                    itemBuilder: (context, index) {
                      final message = messages[index];
                      final isLast = index == messages.length - 1;
                      final isStreamingThisMsg =
                          state.isStreaming &&
                          isLast &&
                          message.role == MessageRole.assistant;
                      return MessageBubble(
                        key: ValueKey(message.id),
                        message: message,
                        isStreaming: isStreamingThisMsg,
                        isActiveLeaf: isLast && !state.isStreaming,
                        onAgentSend: (text, answers) => ref
                            .read(chatProvider.notifier)
                            .sendMessage(text, agentAnswers: answers),
                        // Each answer in the voice of the persona that gave
                        // it (a turn can override the conversation's).
                        footer: message.role == MessageRole.assistant
                            ? SpeakButton(
                                text: message.content,
                                voiceId:
                                    personaVoices[message.personaId ??
                                        personaId] ??
                                    kDefaultVoiceId,
                              )
                            : null,
                      );
                    },
                  ),
          ),
          if (!showPicker && (state.active?.forksOnNextSend ?? false))
            _BranchHint(
              label: keywordOf(
                state.active!.thread
                        .where((m) => m.role == MessageRole.user)
                        .lastOrNull
                        ?.content ??
                    '',
              ),
            ),
          if (!showPicker) const ChatInputBar(),
        ],
      ),
    );
  }

  static Persona? _findPersona(List<Persona> list, String? id) {
    if (id == null) return null;
    for (final p in list) {
      if (p.id == id) return p;
    }
    return null;
  }

  static String _appBarTitle(String? convTitle, Persona? persona) {
    if (convTitle == null) return 'Ol1nLLM';
    if (convTitle == 'New conversation' && persona != null) return persona.name;
    return convTitle;
  }
}

/// Thin strip shown when the active leaf already has children, signalling that
/// the next message will fork a new branch from [label] rather than continue
/// the current one linearly.
class _BranchHint extends StatelessWidget {
  const _BranchHint({required this.label});

  final String label;

  @override
  Widget build(BuildContext context) {
    return Container(
      width: double.infinity,
      color: AppTheme.accent.withValues(alpha: 0.12),
      padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 6),
      child: Row(
        children: [
          const Icon(Icons.call_split, size: 14, color: AppTheme.accent),
          const SizedBox(width: 6),
          Expanded(
            child: Text(
              context.l10n.branchHint(label),
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              style: const TextStyle(color: AppTheme.accent, fontSize: 12),
            ),
          ),
        ],
      ),
    );
  }
}
