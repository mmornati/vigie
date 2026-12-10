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
        "scale": ("Risque", "Prudence", "Rassurant"), "coverage": "% des vérifications ont pu être faites",
        "signals": "Signaux d'alerte", "none": "Aucun signal d'alerte parmi les vérifications faites.",
        "note": "Vigie donne une indication, pas une preuve. Un bon score ne garantit pas une boutique honnête.",
    },
    "en": {
        "name": "Vigie", "q_server": "Address of your Vigie server (https://…)", "q_token": "Your personal token",
        "fail": "Vigie: the check did not happen.", "title": "Vigie",
        "scale": ("Risk", "Caution", "Reassuring"), "coverage": "% of checks could be run",
        "signals": "Warning signs", "none": "No warning sign among the checks that could be run.",
        "note": "Vigie gives an indication, not a proof. A good score does not guarantee an honest shop.",
    },
}
VALUES = ("verdict", "verdict_label", "domain", "score", "coverage")
OBJ = "￼"  # placeholder replaced by an attachment

# The page shown for an answer, as a web page in Quick Look: verdict chip and
# site, the score on a three-zone gauge (the zones are the scoring thresholds,
# 40 and 70), coverage, then the reasons. No script, no remote resource.
#
# The reasons come from the answer's "text" field, whose lines are
# "verdict — site", "score · coverage", then one "• reason" per hit. Once
# "\n• " is replaced by "</li><li>", the first list item holds the two header
# lines (hidden: the page shows those values itself) and each other item is a
# reason. A CSS counter gives their number; the last, fixed item only shows
# when there is no reason.
PAGE_CSS = (
    ":root{color-scheme:light dark;--bg:#f4f1ea;--card:#fff;--ink:#131b29;--mute:#5d6878;--line:#e6e1d6;"
    "--tone:#5d6878;--tint:#eef0f3}"
    ".red{--tone:#c8322b;--tint:#fdecea}.orange{--tone:#c26a0a;--tint:#fdf1e0}.green{--tone:#23803a;--tint:#e6f4ea}"
    "@media(prefers-color-scheme:dark){:root{--bg:#0a1220;--card:#121c2d;--ink:#eef1f6;--mute:#98a4b6;"
    "--line:#223048;--tone:#98a4b6;--tint:#1a2638}"
    ".red{--tone:#ff6b62;--tint:#3a1c1e}.orange{--tone:#ffab4a;--tint:#3a2a16}.green{--tone:#5fd07c;--tint:#16321f}}"
    "*{box-sizing:border-box}"
    "body{margin:0;background:var(--bg);color:var(--ink);font:17px/1.4 -apple-system,system-ui,Helvetica,sans-serif}"
    "main{max-width:620px;margin:0 auto;padding:18px 16px 28px}"
    ".brand{display:flex;align-items:center;gap:8px;font-size:13px;font-weight:600;color:var(--mute);margin:2px 4px 14px}"
    ".brand i{width:9px;height:9px;border-radius:50%;background:#f5b942;box-shadow:0 0 0 4px rgba(245,185,66,.25)}"
    ".hero{background:var(--card);border-radius:22px;padding:22px 20px 20px;border:1px solid var(--line)}"
    ".chip{display:inline-flex;align-items:center;gap:8px;background:var(--tint);color:var(--tone);font-weight:700;"
    "font-size:15px;padding:7px 13px 7px 9px;border-radius:999px}"
    ".chip::before{content:'i';display:grid;place-items:center;width:22px;height:22px;border-radius:50%;"
    "background:var(--tone);color:var(--card);font-size:14px;line-height:1}"
    ".red .chip::before{content:'!'}.orange .chip::before,.unknown .chip::before{content:'?'}"
    ".green .chip::before{content:'\\2713'}"
    "h1{font-size:25px;line-height:1.15;margin:14px 0 2px;overflow-wrap:anywhere}"
    ".score{display:flex;align-items:baseline;gap:6px;margin:22px 0 10px}"
    ".score strong{font-size:46px;line-height:1;font-weight:800;letter-spacing:-.03em;color:var(--tone)}"
    ".score em{font-style:normal;color:var(--mute);font-size:16px}"
    ".gauge{position:relative;height:12px;border-radius:999px;background:linear-gradient(90deg,#d9413a 0 39.4%,"
    "transparent 39.4% 40.6%,#e8962e 40.6% 69.4%,transparent 69.4% 70.6%,#3aa055 70.6%)}"
    ".gauge::after{content:'';position:absolute;top:50%;left:clamp(11px,calc(var(--s)*1%),calc(100% - 11px));"
    "width:22px;height:22px;border-radius:50%;transform:translate(-50%,-50%);background:var(--card);"
    "border:5px solid var(--tone);box-shadow:0 1px 4px rgba(0,0,0,.25)}"
    ".scale{display:flex;font-size:12px;color:var(--mute);margin-top:8px}"
    ".scale span{width:30%}.scale span:first-child{width:40%}.scale span:last-child{text-align:right}"
    ".cov{margin-top:18px;padding-top:14px;border-top:1px solid var(--line);display:flex;align-items:center;"
    "gap:12px;font-size:14px;color:var(--mute)}"
    ".cov u{flex:0 0 74px;height:6px;border-radius:999px;background:var(--line);position:relative;overflow:hidden}"
    ".cov u::after{content:'';position:absolute;top:0;bottom:0;left:0;width:calc(var(--c)*1%);background:var(--mute)}"
    "section{display:flex;flex-direction:column;counter-reset:n}"
    "h2{order:-1;font-size:13px;font-weight:600;color:var(--mute);margin:24px 6px 10px;display:flex;gap:8px;"
    "align-items:center}"
    "h2::after{content:counter(n);background:var(--tone);color:var(--card);font-size:12px;border-radius:999px;"
    "padding:1px 8px}"
    "ul{list-style:none;margin:0;padding:0;background:var(--card);border-radius:18px;border:1px solid var(--line)}"
    "li{display:flex;gap:12px;padding:13px 16px;font-size:16.5px;line-height:1.35;border-top:1px solid var(--line);"
    "counter-increment:n}"
    "li:first-child,li.none{display:none;counter-increment:none}li:nth-child(2){border-top:0}"
    "li.none:nth-child(2){display:flex}"
    "li::before{content:'!';flex:0 0 22px;height:22px;margin-top:1px;border-radius:50%;background:var(--tint);"
    "color:var(--tone);font-weight:800;font-size:14px;display:grid;place-items:center}"
    "li.none::before{content:'\\2713'}"
    ".note{font-size:13px;color:var(--mute);margin:18px 6px 0;line-height:1.45}"
)


def page(lang):
    """The page as a list of strings and ("value", key) placeholders."""
    s = STR[lang]
    return [
        '<!doctype html><html lang="' + lang + '"><head><meta charset="utf-8">'
        '<meta name="viewport" content="width=device-width,initial-scale=1"><title>Vigie</title><style>'
        + PAGE_CSS + '</style></head><body><main class="', ("value", "verdict"),
        '"><div class="brand"><i></i>Vigie</div><div class="hero"><div class="chip">', ("value", "verdict_label"),
        "</div><h1>", ("value", "domain"), '</h1><div class="score"><strong>', ("value", "score"),
        '</strong><em>/ 100</em></div><div class="gauge" style="--s:', ("value", "score"),
        '"></div><div class="scale"><span>%s</span><span>%s</span><span>%s</span></div>' % s["scale"]
        + '<div class="cov"><u style="--c:', ("value", "coverage"), '"></u>', ("value", "coverage"),
        " " + s["coverage"] + "</div></div><section><ul><li>", ("value", "reasons"),
        '</li><li class="none">' + s["none"] + "</li></ul><h2>" + s["signals"] + "</h2></section>"
        '<p class="note">' + s["note"] + "</p></main></body></html>",
    ]


def preview(lang, answer):
    """The page for one answer, as the shortcut would build it (for checks)."""
    vals = dict(answer)
    vals["reasons"] = answer["text"].replace("&", "&amp;").replace("<", "&lt;").replace("\n• ", "</li><li>")
    return "".join(p if isinstance(p, str) else str(vals[p[1]]) for p in page(lang))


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
           ("server", "token", "host", "http", "text", "error", "if", "amp", "lt", "par", "html", "file") + VALUES}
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
        action("text.replace", UUID=ids["par"], WFReplaceTextFind="\n• ", WFReplaceTextReplace="</li><li>",
               WFReplaceTextRegularExpression=False, WFInput=token([output(ids["lt"], "Updated Text")])),
        *[action("getvalueforkey", UUID=ids[k], WFDictionaryKey=k, WFInput=attachment(output(ids["http"], "Contents of URL")))
          for k in VALUES],
        action("gettext", UUID=ids["html"], WFTextActionText=token(
            [p if isinstance(p, str) else output(ids["par" if p[1] == "reasons" else p[1]],
                                                 "Updated Text" if p[1] == "reasons" else "Dictionary Value")
             for p in page(lang)])),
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
