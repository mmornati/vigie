#!/usr/bin/env python3
"""Build the Vigie shortcut for iOS, iPadOS and macOS.

    python3 shortcuts/build.py fr build/Vigie-fr.shortcut
    shortcuts sign --mode anyone --input build/Vigie-fr.shortcut --output Vigie.shortcut   # on a Mac

The file asks for the server address and the personal token when it is added
(import questions); neither is stored in the repository. It sends the site's
address only (https://host/), never the page, and shows the "text" field of the
answer, or the error code when the check did not happen.
"""
import plistlib
import sys
import uuid

STR = {
    "fr": {
        "name": "Vigie", "q_server": "Adresse de votre serveur Vigie (https://…)", "q_token": "Votre jeton personnel",
        "fail": "Vigie : vérification impossible.", "title": "Vigie",
    },
    "en": {
        "name": "Vigie", "q_server": "Address of your Vigie server (https://…)", "q_token": "Your personal token",
        "fail": "Vigie: the check did not happen.", "title": "Vigie",
    },
}
OBJ = "￼"  # placeholder replaced by an attachment

# The page shown for an answer, as a web page in Quick Look. The first line
# (verdict and site) sits in a band of the verdict's colour; the second
# (score, coverage) is muted; the rest are the reasons. No script, no remote
# resource.
PAGE_HEAD = (
    '<!doctype html><html><head><meta charset="utf-8">'
    '<meta name="viewport" content="width=device-width,initial-scale=1"><style>'
    ":root{color-scheme:light dark;--bg:#f4f1ea;--card:#fff;--ink:#1c2430;--mute:#5b6675;--band:#5b6675}"
    "@media(prefers-color-scheme:dark){:root{--bg:#0a1220;--card:#131d2e;--ink:#e8ecf2;--mute:#9aa6b8}}"
    "body{margin:0;padding:18px;background:var(--bg);color:var(--ink);"
    "font:18px/1.4 -apple-system,system-ui,Helvetica,sans-serif}"
    "main{background:var(--card);border-radius:18px;overflow:hidden;max-width:620px;margin:0 auto;padding-bottom:10px}"
    "p{margin:0;padding:11px 20px}"
    "p:first-child{background:var(--band);color:#fff;font-size:24px;font-weight:700;line-height:1.25;padding:20px}"
    "p:nth-child(2){color:var(--mute);font-size:15px;padding:14px 20px 8px}"
    "p:nth-child(n+3){padding-left:34px;text-indent:-13px}"
    ".red{--band:#c62828}.orange{--band:#c2660a}.green{--band:#2e7d32}"
    '</style></head><body><main class="'
)
PAGE_TAIL = "</p></main></body></html>"


def token(parts):
    """A text made of strings and variable references."""
    text, attachments = "", {}
    for part in parts:
        if isinstance(part, str):
            text += part
        else:
            attachments["{%d, 1}" % len(text)] = part
            text += OBJ
    return {"Value": {"string": text, "attachmentsByRange": attachments}, "WFSerializationType": "WFTextTokenString"}


def attachment(ref):
    return {"Value": ref, "WFSerializationType": "WFTextTokenAttachment"}


def output(uid, name):
    return {"Type": "ActionOutput", "OutputUUID": uid, "OutputName": name}


def variable(name):
    return {"Type": "Variable", "VariableName": name}


def fields(pairs):
    items = [{"WFItemType": 0, "WFKey": token([k]), "WFValue": token(v)} for k, v in pairs]
    return {"Value": {"WFDictionaryFieldValueItems": items}, "WFSerializationType": "WFDictionaryFieldValue"}


def action(identifier, **params):
    return {"WFWorkflowActionIdentifier": "is.workflow.actions." + identifier, "WFWorkflowActionParameters": params}


def build(lang):
    s = STR[lang]
    ids = {k: str(uuid.uuid5(uuid.NAMESPACE_URL, "vigie-shortcut-" + k)).upper() for k in
           ("server", "token", "host", "http", "text", "error", "if", "amp", "lt", "par", "verdict", "html", "file")}
    shared = {"Type": "ExtensionInput"}
    actions = [
        action("gettext", UUID=ids["server"], WFTextActionText="https://vigie.example.org"),
        action("setvariable", WFVariableName="Server", WFInput=attachment(output(ids["server"], "Text"))),
        action("gettext", UUID=ids["token"], WFTextActionText=""),
        action("setvariable", WFVariableName="Token", WFInput=attachment(output(ids["token"], "Text"))),
        action("geturlcomponent", UUID=ids["host"], WFURLComponent="Host", WFURL=token([shared])),
        action("downloadurl", UUID=ids["http"], WFURL=token([variable("Server"), "/v1/check"]), WFHTTPMethod="POST",
               ShowHeaders=True, WFHTTPBodyType="JSON",
               WFHTTPHeaders=fields([("Authorization", ["Bearer ", variable("Token")])]),
               WFJSONValues=fields([("url", ["https://", output(ids["host"], "Component of URL"), "/"]), ("lang", [lang])])),
        action("getvalueforkey", UUID=ids["text"], WFDictionaryKey="text", WFInput=attachment(output(ids["http"], "Contents of URL"))),
        action("conditional", GroupingIdentifier=ids["if"], WFControlFlowMode=0, WFCondition=100,
               WFInput={"Type": "Variable", "Variable": attachment(output(ids["text"], "Dictionary Value"))}),
        # The answer becomes a small web page, shown full screen: an alert cuts
        # long answers. The text is escaped first, so nothing in it is markup.
        action("text.replace", UUID=ids["amp"], WFReplaceTextFind="&", WFReplaceTextReplace="&amp;",
               WFReplaceTextRegularExpression=False, WFInput=token([output(ids["text"], "Dictionary Value")])),
        action("text.replace", UUID=ids["lt"], WFReplaceTextFind="<", WFReplaceTextReplace="&lt;",
               WFReplaceTextRegularExpression=False, WFInput=token([output(ids["amp"], "Updated Text")])),
        action("text.replace", UUID=ids["par"], WFReplaceTextFind="\n", WFReplaceTextReplace="</p><p>",
               WFReplaceTextRegularExpression=False, WFInput=token([output(ids["lt"], "Updated Text")])),
        action("getvalueforkey", UUID=ids["verdict"], WFDictionaryKey="verdict", WFInput=attachment(output(ids["http"], "Contents of URL"))),
        action("gettext", UUID=ids["html"], WFTextActionText=token(
            [PAGE_HEAD, output(ids["verdict"], "Dictionary Value"), '"><p>', output(ids["par"], "Updated Text"), PAGE_TAIL])),
        action("setitemname", UUID=ids["file"], WFName="Vigie.html", WFInput=attachment(output(ids["html"], "Text"))),
        action("previewdocument", WFInput=attachment(output(ids["file"], "Renamed Item"))),
        action("conditional", GroupingIdentifier=ids["if"], WFControlFlowMode=1),
        action("getvalueforkey", UUID=ids["error"], WFDictionaryKey="error", WFInput=attachment(output(ids["http"], "Contents of URL"))),
        action("alert", WFAlertActionTitle=s["title"], WFAlertActionCancelButtonShown=False,
               WFAlertActionMessage=token([s["fail"], " ", output(ids["error"], "Dictionary Value")])),
        action("conditional", GroupingIdentifier=ids["if"], WFControlFlowMode=2),
    ]
    return {
        "WFWorkflowName": s["name"],
        "WFWorkflowClientVersion": "2607.0.3",
        "WFWorkflowMinimumClientVersion": 900,
        "WFWorkflowMinimumClientVersionString": "900",
        "WFWorkflowIcon": {"WFWorkflowIconStartColor": 255 + (0x0A << 24) + (0x12 << 16) + (0x20 << 8), "WFWorkflowIconGlyphNumber": 59771},
        "WFWorkflowTypes": ["ActionExtension"],
        "WFWorkflowHasShortcutInputVariables": True,
        "WFWorkflowInputContentItemClasses": ["WFURLContentItem", "WFSafariWebPageContentItem"],
        "WFWorkflowOutputContentItemClasses": [],
        "WFWorkflowHasOutputFallback": False,
        "WFWorkflowImportQuestions": [
            {"ActionIndex": 0, "Category": "Parameter", "ParameterKey": "WFTextActionText", "Text": s["q_server"], "DefaultValue": "https://"},
            {"ActionIndex": 2, "Category": "Parameter", "ParameterKey": "WFTextActionText", "Text": s["q_token"], "DefaultValue": ""},
        ],
        "WFWorkflowActions": actions,
    }


if __name__ == "__main__":
    lang, path = sys.argv[1], sys.argv[2]
    with open(path, "wb") as f:
        plistlib.dump(build(lang), f, fmt=plistlib.FMT_BINARY)
    print(path)
