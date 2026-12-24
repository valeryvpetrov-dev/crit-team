// Compatibility for profiles that opted into browser audio before the sound plugin.
let audio;
window.addEventListener('crit-notifications-enabled', () => {
  audio ??= new AudioContext();
  void audio.resume();
});
window.addEventListener('crit-inbox-update', ping);

function ping() {
  if (!audio || audio.state !== 'running') return;
  const tone = audio.createOscillator();
  const gain = audio.createGain();
  tone.frequency.value = 620;
  gain.gain.setValueAtTime(0.06, audio.currentTime);
  gain.gain.exponentialRampToValueAtTime(0.001, audio.currentTime + 0.19);
  tone.connect(gain).connect(audio.destination);
  tone.start();
  tone.stop(audio.currentTime + 0.20);
}
