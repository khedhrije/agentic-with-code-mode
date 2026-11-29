// Mode vocal : synthèse (lecture des réponses) et dictée (saisie au
// micro). Les blobs audio sont joués localement, l'upload dicté est
// converti en WAV 16 bits avant l'envoi.

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { apiUrl } from "./http";

/** Réglages du mode vocal (activation, voix) — partagés admin/chat. */
export interface VoiceSettings {
  enabled: boolean;
  voice_id: string;
}

const voiceKeys = { settings: ["voice", "settings"] as const };

export function useVoiceSettings() {
  return useQuery({
    queryKey: voiceKeys.settings,
    staleTime: 10_000,
    queryFn: async (): Promise<VoiceSettings> =>
      (
        await fetch(apiUrl("/api/voice/settings")).then((r) => {
          if (!r.ok) throw new Error("réglages vocaux indisponibles");
          return r.json() as Promise<VoiceSettings>;
        })
      ),
  });
}

export function useUpdateVoiceSettings() {
  const client = useQueryClient();
  return useMutation({
    mutationFn: async (body: { enabled?: boolean; voice_id?: string }) => {
      const response = await fetch(apiUrl("/api/admin/voice"), {
        method: "PATCH",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(body),
      });
      if (!response.ok) {
        let message = "mise à jour échouée";
        try {
          const data = await response.json();
          if (typeof data.error === "string") message = data.error;
        } catch { /* corps non JSON */ }
        throw new Error(message);
      }
      return (await response.json()) as VoiceSettings;
    },
    onSuccess: () => void client.invalidateQueries({ queryKey: voiceKeys.settings }),
  });
}

/** Synthétise un texte en audio (wav) et retourne l'URL d'objet. */
export async function synthesizeSpeech(
  text: string,
  voiceId?: string,
  conversationId?: string,
): Promise<string> {
  const response = await fetch(apiUrl("/api/voice/tts"), {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({
      text,
      voice_id: voiceId,
      ...(conversationId !== undefined ? { conversation_id: conversationId } : {}),
    }),
  });
  if (!response.ok) {
    let message = "synthèse échouée";
    try {
      const data = await response.json();
      if (typeof data.error === "string") message = data.error;
    } catch { /* corps non JSON */ }
    throw new Error(message);
  }
  const blob = await response.blob();
  return URL.createObjectURL(blob);
}

export interface TranscriptionResult {
  text: string;
  duration_ms: number;
}

/** Transcrit un enregistrement (converti en WAV 16 bits mono). */
export async function transcribeAudio(
  recorded: Blob,
  conversationId?: string,
): Promise<TranscriptionResult> {
  const wav = await toWavMono16(recorded);
  const form = new FormData();
  form.append("file", wav, "speech.wav");
  if (conversationId !== undefined) form.append("conversation_id", conversationId);
  const response = await fetch(apiUrl("/api/voice/asr"), { method: "POST", body: form });
  if (!response.ok) {
    let message = "transcription échouée";
    try {
      const data = await response.json();
      if (typeof data.error === "string") message = data.error;
    } catch { /* corps non JSON */ }
    throw new Error(message);
  }
  return (await response.json()) as TranscriptionResult;
}

/** Convertit un blob audio (webm/ogg…) en WAV PCM 16 bits mono,
 *  encodé en local via AudioContext. Fréquences acceptées par l'api :
 *  8 000, 16 000, 22 050, 24 000, 32 000, 44 100, 48 000 Hz. */
async function toWavMono16(recorded: Blob): Promise<Blob> {
  const arrayBuffer = await recorded.arrayBuffer();
  const ctx = new AudioContext();
  try {
    const audio = await ctx.decodeAudioData(arrayBuffer);
    const sampleRate = pickSampleRate(ctx.sampleRate);
    // Mixage mono.
    const mono = new Float32Array(Math.ceil(audio.length * (sampleRate / audio.sampleRate)));
    const ratio = audio.sampleRate / sampleRate;
    for (let i = 0; i < mono.length; i++) {
      const sourceIndex = Math.min(Math.floor(i * ratio), audio.length - 1);
      let sum = 0;
      for (let channel = 0; channel < audio.numberOfChannels; channel++) {
        sum += audio.getChannelData(channel)[sourceIndex];
      }
      mono[i] = sum / audio.numberOfChannels;
    }
    return encodeWav(mono, sampleRate);
  } finally {
    void ctx.close();
  }
}

function pickSampleRate(rate: number): number {
  const allowed = [8000, 16000, 22050, 24000, 32000, 44100, 48000];
  // La plus proche autorisée, sans dépasser le max supporté.
  const capped = Math.min(rate, 48000);
  let best = allowed[0];
  for (const candidate of allowed) {
    if (Math.abs(candidate - capped) < Math.abs(best - capped)) best = candidate;
  }
  return best;
}

function encodeWav(samples: Float32Array, sampleRate: number): Blob {
  const bytesPerSample = 2;
  const buffer = new ArrayBuffer(44 + samples.length * bytesPerSample);
  const view = new DataView(buffer);
  const writeString = (offset: number, text: string) => {
    for (let i = 0; i < text.length; i++) view.setUint8(offset + i, text.charCodeAt(i));
  };
  writeString(0, "RIFF");
  view.setUint32(4, 36 + samples.length * bytesPerSample, true);
  writeString(8, "WAVE");
  writeString(12, "fmt ");
  view.setUint32(16, 16, true); // taille du bloc fmt
  view.setUint16(20, 1, true); // PCM
  view.setUint16(22, 1, true); // mono
  view.setUint32(24, sampleRate, true);
  view.setUint32(28, sampleRate * bytesPerSample, true); // octets/s
  view.setUint16(32, bytesPerSample, true); // alignement
  view.setUint16(34, 16, true); // bits
  writeString(36, "data");
  view.setUint32(40, samples.length * bytesPerSample, true);
  let offset = 44;
  for (let i = 0; i < samples.length; i++) {
    const clamped = Math.max(-1, Math.min(1, samples[i]));
    view.setInt16(offset, clamped < 0 ? clamped * 0x8000 : clamped * 0x7fff, true);
    offset += bytesPerSample;
  }
  return new Blob([buffer], { type: "audio/wav" });
}
