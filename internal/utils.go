package internal

import (
	"context"
	"log"

	"github.com/impactscope-organization/wobsongo/external"
)

// User-facing progress messages shown while a job is running — French,
// informal "tu" register (WobSongo_Response_Logic_Heuristics_v2.md §5).
const (
	MsgCheckingClaim        = "🔍 Je vérifie l'information..."
	MsgThinking             = "💬 Je réfléchis..."
	MsgCheckingVideo        = "⏳ Un instant, je vérifie ça pour toi..."
	MsgTranscribing         = "📝 La vidéo est en cours de transcription..."
	MsgEmptyAnswer          = "Désolé, je n'ai pas pu vérifier cela pour le moment. Peux-tu reformuler ta question ?"
	MsgNotInstagramReel     = "Ce lien Instagram ne pointe pas vers un Reel. Envoie-moi le lien d'un Reel Instagram (il contient /reel/) pour que je vérifie la vidéo."
	MsgNotFacebookVideo     = "Ce lien Facebook ne pointe pas vers une vidéo ou un Reel. Envoie-moi le lien d'un Reel ou d'une vidéo Facebook pour que je vérifie la vidéo."
	MsgUnsupportedVideoLink = "Désolé, je peux seulement traiter les liens de vidéos TikTok, " +
		"de Reels Instagram et de vidéos Facebook. Envoie-moi un de ces liens si tu veux que je vérifie la vidéo."
	MsgInstagramReelUnavailable = "Je n'ai pas pu récupérer ce Reel Instagram. Il est peut-être privé ou supprimé. Vérifie le lien et renvoie-le-moi."
	MsgFacebookReelUnavailable  = "Je n'ai pas pu récupérer cette vidéo Facebook. Elle est peut-être privée ou supprimée. Vérifie le lien et renvoie-le-moi."
)

// notifyBotFailed sends a failed NotifyExtractDone callback to the bot.
// cause is logged server-side only — never forwarded to the user, since it's
// raw internal error text (often English, sometimes technical detail).
// userMessage is the French, user-facing sentence actually sent over the
// wire. Missing extraction IDs and callback failures are logged but not
// returned.
func NotifyBotFailed(
	ctx context.Context,
	botClient *external.BotClient,
	component string,
	extractionID string,
	cause error,
	userMessage string,
) {
	log.Printf("[%s] failure: %v", component, cause)
	if extractionID == "" {
		return
	}
	if err := botClient.NotifyExtractDone(
		ctx,
		extractionID,
		"failed",
		userMessage,
		nil,
	); err != nil {
		log.Printf("[%s] failed to notify bot (fait-doneled case): %v", component, err)
	}
}

// notifyBotProgress sends an interim status update to the bot.
func NotifyBotProgress(
	ctx context.Context,
	botClient *external.BotClient,
	component string,
	extractionID string,
	message string,
) {
	if extractionID == "" {
		return
	}
	if err := botClient.NotifyExtractDone(
		ctx,
		extractionID,
		"processing",
		"",
		&external.ExtractCallbackData{Answer: message},
	); err != nil {
		log.Printf("[%s] failed to notify progress: %v", component, err)
	}
}
