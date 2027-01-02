# Dictation uses the browser's own speech recognition, and iPhones get none

Dictation runs on the speech recognition built into the browser, which usually sends the audio to the browser's maker, such as Google. The user accepts that, because the server's capacity is for the agents and the alternative is heavy on the phone. No audio ever reaches the Sprintmind server.

iPhones and iPads show no mic button although their browsers offer the same API. On iOS 27 the first dictation works and later ones often hear nothing ([WebKit bug 321436](https://bugs.webkit.org/show_bug.cgi?id=321436)). The user chose no button over one that lets them down.

## Considered Options

- **A speech model in the browser (Moonshine).** Open source, and the audio stays on the device. Rejected: a large download, the phone's own power, and unproven speed on a phone.
- **A speech model on the server.** Rejected: a default server has 2 cores and 4 GB, which the agents need.
- **Showing the mic on iPhones with a message when it hears nothing.** Rejected by the user.

## Consequences

- Browsers without the API get no dictation.
- Someone has to check Apple's bug and turn the button on for iPhones and iPads once it is fixed.
