-- Modified by Alertmanager NG for the silence details and matching alerts.


module Views.SilenceView.Views exposing (view)

import Data.GettableAlert exposing (GettableAlert)
import Data.GettableSilence exposing (GettableSilence)
import Dict
import Html exposing (Html, dd, div, dl, dt, h2, section, text)
import Html.Attributes exposing (class)
import Types exposing (Msg(..))
import Utils.Date exposing (dateTimeFormat)
import Utils.List
import Utils.Types exposing (ApiData(..))
import Utils.Views exposing (annotationButton, error, labelButton, loading)
import Views.Shared.SilencePreview
import Views.SilenceList.SilenceView exposing (actions, confirmation, stateBadge)
import Views.SilenceView.Types as SilenceViewTypes exposing (Model)


view : Model -> Html Msg
view { silence, alerts, activeAlertId, showConfirmationDialog } =
    case silence of
        Success sil ->
            viewSilence activeAlertId alerts sil showConfirmationDialog

        Failure msg ->
            error msg

        _ ->
            loading


viewSilence : Maybe String -> ApiData (List GettableAlert) -> GettableSilence -> Bool -> Html Msg
viewSilence activeAlertId alerts silence showPromptDialog =
    let
        annotations =
            Maybe.withDefault Dict.empty silence.annotations
    in
    div [ class "silence-split" ]
        [ section [ class "silence-panel silence-details" ]
            [ div [ class "silence-row" ]
                [ stateBadge silence.status.state
                , actions silence (MsgForSilenceView SilenceViewTypes.ConfirmDestroySilence)
                ]
            , if String.isEmpty (String.trim silence.comment) then
                text ""

              else
                h2 [] [ text silence.comment ]
            , dl []
                [ field "Matchers" <|
                    div [ class "silence-tags" ] <|
                        List.map (Utils.List.mstring >> labelButton Nothing) silence.matchers
                , field "Starts at" (text (dateTimeFormat silence.startsAt))
                , field "Ends at" (text (dateTimeFormat silence.endsAt))
                , field "Updated at" (text (dateTimeFormat silence.updatedAt))
                , field "Created by"
                    (text
                        (if String.isEmpty silence.createdBy then
                            "—"

                         else
                            silence.createdBy
                        )
                    )
                , if Dict.isEmpty annotations then
                    text ""

                  else
                    field "Annotations" <|
                        div [ class "silence-tags" ] <|
                            List.map annotationButton (Dict.toList annotations)
                , field "Silence ID" (text silence.id)
                ]
            ]
        , section [ class "silence-panel silence-preview" ]
            [ h2 [] [ text "Matching alerts" ]
            , Views.Shared.SilencePreview.view activeAlertId alerts
                |> Html.map (SilenceViewTypes.SetActiveAlert >> MsgForSilenceView)
            ]
        , if showPromptDialog then
            confirmation silence True (MsgForSilenceView (SilenceViewTypes.Reload silence.id))

          else
            text ""
        ]


field : String -> Html Msg -> Html Msg
field key content =
    div []
        [ dt [] [ text key ]
        , dd [] [ content ]
        ]
