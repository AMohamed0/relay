// Local voice dictation into the composer using macOS / WebKit SpeechRecognition.
// Never sends audio to any external service of Relay's own.
import { useEffect, useRef, useState } from "react";

type RecognitionEvent = {
  resultIndex: number;
  results: {
    length: number;
    [index: number]: { isFinal: boolean; 0: { transcript: string } };
  };
};

type RecognitionError = { error?: string };

type Recognition = {
  continuous: boolean;
  interimResults: boolean;
  lang: string;
  onresult: ((event: RecognitionEvent) => void) | null;
  onerror: ((event: RecognitionError) => void) | null;
  onend: (() => void) | null;
  start: () => void;
  stop: () => void;
};

type RecognitionCtor = new () => Recognition;

function ctor(): RecognitionCtor | undefined {
  const w = window as unknown as { SpeechRecognition?: RecognitionCtor; webkitSpeechRecognition?: RecognitionCtor };
  return w.SpeechRecognition ?? w.webkitSpeechRecognition;
}

export function useVoice({
  disabled,
  append,
  problem,
}: {
  disabled: boolean;
  append: (spoken: string) => void;
  problem: (text: string) => void;
}) {
  const [listening, setListening] = useState(false);
  const [interim, setInterim] = useState("");
  const rec = useRef<Recognition | null>(null);
  const appendRef = useRef(append);
  appendRef.current = append;

  function stop() {
    const active = rec.current;
    rec.current = null;
    if (active) {
      try {
        active.stop();
      } catch {
        // Already stopped.
      }
    }
    setListening(false);
    setInterim("");
  }

  function start() {
    if (disabled || rec.current) return;
    const Speech = ctor();
    if (!Speech) {
      problem("Voice dictation is unavailable here. Use macOS Dictation (Edit -> Start Dictation) in the message box.");
      return;
    }
    problem("");
    try {
      const instance = new Speech();
      instance.continuous = true;
      instance.interimResults = true;
      instance.lang = navigator.language || "en-US";
      instance.onresult = (event) => {
        let finals = "";
        let draft = "";
        for (let i = event.resultIndex; i < event.results.length; i++) {
          const chunk = event.results[i][0]?.transcript ?? "";
          if (event.results[i].isFinal) finals += chunk;
          else draft += chunk;
        }
        if (finals.trim()) appendRef.current(finals.trim());
        setInterim(draft.trim());
      };
      instance.onerror = (event) => {
        if (event.error === "not-allowed" || event.error === "service-not-allowed") {
          problem("Microphone access was denied. Allow Relay in System Settings -> Privacy & Security -> Microphone.");
        } else if (event.error && event.error !== "no-speech" && event.error !== "aborted") {
          problem("Voice dictation stopped (" + event.error + ").");
        }
        stop();
      };
      instance.onend = () => {
        rec.current = null;
        setListening(false);
        setInterim("");
      };
      rec.current = instance;
      instance.start();
      setListening(true);
    } catch {
      stop();
      problem("Could not start voice dictation. Use macOS Dictation (Edit -> Start Dictation).");
    }
  }

  function toggle() {
    if (listening) stop();
    else start();
  }

  useEffect(() => {
    if (disabled && rec.current) stop();
  }, [disabled]);

  useEffect(() => () => stop(), []);

  return { listening, interim, start, stop, toggle };
}
