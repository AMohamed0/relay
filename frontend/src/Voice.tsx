// Voice dictation into the message box.
// In Relay.app on macOS this uses native macOS Speech Recognition via the Go
// Voice service. In the browser preview it falls back to Web SpeechRecognition.
import { useEffect, useRef, useState } from "react";
import { Events } from "@wailsio/runtime";
import { RelayVoiceUpdated } from "../bindings/events";
import { Voice } from "../bindings/github.com/AMohamed0/relay/internal/desktop";
import type { VoiceEvent } from "../bindings/github.com/AMohamed0/relay/internal/desktop";
import { message } from "./state";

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

function webSpeechCtor(): RecognitionCtor | undefined {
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
  const nativeId = useRef<number | null>(null);
  const starting = useRef(false);
  const cancelled = useRef(false);
  const earlyEvents = useRef<VoiceEvent[]>([]);
  const listeningRef = useRef(false);
  listeningRef.current = listening;
  const appendRef = useRef(append);
  appendRef.current = append;
  const problemRef = useRef(problem);
  problemRef.current = problem;

  function applyNativeEvent(data: VoiceEvent) {
    if (nativeId.current === null || data.session !== nativeId.current) return;
    if (data.final && data.final.trim()) appendRef.current(data.final.trim());
    if (data.error) problemRef.current(data.error);
    if (data.listening) {
      setListening(true);
      setInterim(data.interim ?? "");
    } else {
      nativeId.current = null;
      setListening(false);
      setInterim("");
    }
  }

  useEffect(() => {
    return Events.On(RelayVoiceUpdated, (event) => {
      const data = event.data as VoiceEvent | undefined;
      if (!data) return;
      if (starting.current) {
        earlyEvents.current.push(data);
        return;
      }
      applyNativeEvent(data);
    });
  }, []);

  function stopWeb() {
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

  function stop() {
    if (starting.current) cancelled.current = true;
    if (nativeId.current !== null) {
      setListening(false);
      void Voice.Stop().catch(() => undefined);
    }
    if (rec.current) stopWeb();
  }

  function startWeb() {
    const Speech = webSpeechCtor();
    if (!Speech) {
      problemRef.current("Voice dictation is unavailable here. Use macOS Dictation (Edit -> Start Dictation) in the message box.");
      return;
    }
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
          problemRef.current("Microphone access was denied. Allow Relay in System Settings -> Privacy & Security -> Microphone.");
        } else if (event.error && event.error !== "no-speech" && event.error !== "aborted") {
          problemRef.current("Voice dictation stopped (" + event.error + ").");
        }
        stopWeb();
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
      stopWeb();
      problemRef.current("Could not start voice dictation. Use macOS Dictation (Edit -> Start Dictation).");
    }
  }

  function start() {
    if (disabled || starting.current || rec.current || listeningRef.current) return;
    starting.current = true;
    cancelled.current = false;
    earlyEvents.current = [];
    problemRef.current("");
    void (async () => {
      let useNative = false;
      try {
        useNative = await Voice.Available();
      } catch {
        useNative = false;
      }
      if (cancelled.current) {
        starting.current = false;
        earlyEvents.current = [];
        return;
      }
      if (!useNative) {
        starting.current = false;
        earlyEvents.current = [];
        startWeb();
        return;
      }
      try {
        const session = await Voice.Start(navigator.language || "");
        const buffered = earlyEvents.current;
        earlyEvents.current = [];
        starting.current = false;
        if (cancelled.current) {
          void Voice.Stop().catch(() => undefined);
          return;
        }
        nativeId.current = session;
        setListening(true);
        setInterim("");
        for (const ev of buffered) applyNativeEvent(ev);
      } catch (error) {
        starting.current = false;
        earlyEvents.current = [];
        nativeId.current = null;
        setListening(false);
        setInterim("");
        problemRef.current(message(error));
      }
    })();
  }

  function toggle() {
    if (listeningRef.current || starting.current) stop();
    else start();
  }

  useEffect(() => {
    if (disabled && (rec.current || nativeId.current !== null || starting.current)) stop();
  }, [disabled]);

  useEffect(() => () => {
    if (starting.current) cancelled.current = true;
    if (nativeId.current !== null) {
      nativeId.current = null;
      void Voice.Stop().catch(() => undefined);
    }
    if (rec.current) {
      const active = rec.current;
      rec.current = null;
      try {
        active.stop();
      } catch {
        // Already stopped.
      }
    }
  }, []);

  return { listening, interim, start, stop, toggle };
}
