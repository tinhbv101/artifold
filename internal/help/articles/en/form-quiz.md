# Mark form answers

A form can mark its answers by itself, for example a test after a training session. Anyone who can edit the form can set the answer key. Nobody else ever gets the key through the page, the public link, an export or the API. A read-only API key cannot read the key or other people's answers either; that takes an API key with write access.

## Set the answer key

1. Write the questions first. Then open the form's page menu and choose **Marking**.
2. Tick **Mark the answers** and set the **Pass mark (%)**.
3. Give points to each question you want marked and set its right answer. A question without points is not marked.
4. Click **Save marking**.

| Question | How it is marked |
| --- | --- |
| One choice | The option you ticked |
| Several choices | All the options you ticked, none missing and none extra |
| Number | Equal to the right number, within the tolerance |
| Short text | One of the accepted spellings; letter case and extra spaces are ignored |
| Long text | By hand |

In a short text two ways to place an accent, such as “hoà” and “hòa”, are two spellings; list both.

A question hidden by its conditions does not count towards that person's maximum. So do not let people choose a branch with fewer hard questions.

## Tries and what people see

- Leave **Tries** empty for no limit. With a limit only members can respond, so turn off answers through the public link first.
- Afterwards a person sees only passed or not, the score, or the right answers too, as you choose. People see only their own result.
- Showing the right answers needs a limit on tries. They appear only once the person has no try left or the form is closed. If you then allow more tries or reopen the form, people who saw the answers can try again.
- With no limit on tries, a person can try many times to work out the answers, above all when the score is shown.
- A question hidden by a condition does not count in the maximum of that response. The **Marking** page names these questions so that you can check them before you turn marking on.
- If the connection drops while sending, just send again: the same response is stored once and uses one try.

## Mark by hand

A response with a long text question stays **Waiting to be marked** until someone marks it. Open **Marking**, click **Mark by hand**, give the points and click **Save points**. You see the sender's name if you can view the answer sheet. The person opens the form again to see the result; no notice is sent.

## When questions or the key change

- Rename a question, or an option in the editor, and the key follows.
- Delete any option, delete the question or change its kind, and the key no longer fits. People who can edit the form are told, and new responses wait to be marked instead of being marked wrongly. Save the key again, or put the question back as it was, and the key fits again.
- Changing the key does not change old results by itself, and waiting responses are not marked by themselves. The **Marking** page says how many responses would change; click the button there to mark them again. Points given by hand are always kept, even when the new key would mark otherwise. If the question now gives fewer points, the response counts as that question's maximum; raise the points again and the points you gave come back.
- While marking is on, guests can change the title and the description of the form but not its questions, because changing questions can give the key away.
- If the answer sheet has no room for the score columns, marking cannot be turned on. It can always be turned off, unless the form is locked.

## The answer sheet, copies and templates

- The answer sheet gets three columns: “Điểm” (score), “Điểm tối đa” (maximum) and “Kết quả” (result). Anyone who can view the sheet sees everyone's score. The columns only repeat the result; editing them does not change it. Deleting a row of the sheet does not delete the marked response either: the try, the result and a response that waits to be marked by hand stay.
- Copying a form takes the key along only if you can edit the original. Results are never copied.
- Team templates do not keep the answer key.
- A form that marks its answers cannot have approval steps. A form page with its own script takes no answers while marking is on.
