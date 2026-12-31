import type { ChannelConfigList, Person, SenderBinding } from "./api";

export function setupSteps(config: ChannelConfigList, people: Person[], accounts: SenderBinding[]): string[] {
  const { owner, channels, providers } = config;
  const person = people.find((p) => p.name === owner);
  const steps: string[] = [];
  if (!owner) steps.push("Set owner in pao.yaml and restart pao.");
  else if (!person?.operator) steps.push(`In People, make sure ${owner} exists and can act as operator.`);

  // A pending claim isn't in the configuration yet. A saved channel may
  // still be waiting for restart or have lost its owner's account.
  const owned = channels.filter((c) => owner && c.owner === owner);
  const reached = owned.find((c) => c.name === person?.reaches && c.applied);
  const readable = providers.filter((p) => p.credential.resolves);
  if (reached && !readable.some((p) => p.name === reached.provider)) {
    steps.push(`Check Connections and fix the credential for ${reached.provider} in pao.yaml.`);
  } else if (!readable.length) {
    steps.push("Configure a provider with a readable bot token in pao.yaml. Check Connections under Conversations.");
  }

  if (!owned.length) {
    if (!accounts.some((a) => a.subject === owner && readable.some((p) => p.name === a.channel))) {
      steps.push("Invite the owner in People and send /register <code> to the bot.");
    }
    steps.push("Add a conversation in Conversations and post /claim <token> there.");
  } else if (!reached) {
    steps.push(owned.some((c) => !c.applied)
      ? "Restart pao to apply the owner's conversation."
      : "Check the owner's chat account in People and choose a working conversation for their questions.");
  } else if (!accounts.some((a) => a.subject === owner && a.channel === reached.provider)) {
    steps.push(`In People, link ${owner} to a chat account on ${reached.provider}.`);
  }
  return steps;
}
