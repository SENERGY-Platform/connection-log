/*
 * Copyright 2026 InfAI (CC SES)
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *    http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/SENERGY-Platform/connection-log/pkg/api/util"
	"github.com/SENERGY-Platform/connection-log/pkg/controller"
	"github.com/SENERGY-Platform/connection-log/pkg/model"
	deviceRepo "github.com/SENERGY-Platform/device-repository/lib/client"
	"github.com/julienschmidt/httprouter"
)

// PostQueryConnectionQuality godoc
// @Summary Query connection quality of devices
// @Description Evaluate the connection history of devices within the period [since, until): number of state changes, flapping and whether outages occur only during working time. Devices the caller may not access are omitted. A device without any history entry is not omitted but returned with no_data=true. The thresholds and the timezone the working time refers to are part of the response. Without configuration that is the zone of the service, in a container mostly UTC.
// @Tags Historical states
// @Accept json
// @Produce	json
// @Security Bearer
// @Param query body model.ConnectionQualityQuery true "query object"
// @Success	200 {object} model.ConnectionQualityResult "connection quality"
// @Failure	400 {string} string "error message"
// @Failure	500 {string} string "error message"
// @Router /historical/query/connection-quality [post]
func PostQueryConnectionQuality(ctrl *controller.Controller, _ deviceRepo.Interface) (string, string, httprouter.Handle) {
	return http.MethodPost, "/historical/query/connection-quality", func(writer http.ResponseWriter, request *http.Request, params httprouter.Params) {
		var query model.ConnectionQualityQuery
		err := json.NewDecoder(request.Body).Decode(&query)
		if err != nil {
			http.Error(writer, err.Error(), http.StatusBadRequest)
			return
		}
		if err = validateConnectionQualityQuery(query); err != nil {
			http.Error(writer, err.Error(), http.StatusBadRequest)
			return
		}
		ids, err := ctrl.PermissionsFilterIDs(util.GetAuthToken(request), query.IDs)
		if err != nil {
			http.Error(writer, err.Error(), http.StatusInternalServerError)
			return
		}
		res, err := ctrl.GetConnectionQuality(request.Context(), ids, query.Since, query.Until)
		if err != nil {
			http.Error(writer, err.Error(), http.StatusInternalServerError)
			return
		}
		writer.Header().Set("Content-Type", "application/json; charset=utf-8")
		if err = json.NewEncoder(writer).Encode(res); err != nil {
			http.Error(writer, err.Error(), http.StatusInternalServerError)
			return
		}
	}
}

func validateConnectionQualityQuery(query model.ConnectionQualityQuery) error {
	if len(query.IDs) == 0 {
		return errors.New("missing ids")
	}
	for _, id := range query.IDs {
		if id == "" {
			return errors.New("missing id parameter")
		}
		kind, err := controller.GetKindFromId(id, false)
		if err != nil {
			return fmt.Errorf("%s: %w", id, err)
		}
		if kind != model.DeviceKind {
			return fmt.Errorf("%s: connection quality only handles devices", id)
		}
	}
	if query.Since.IsZero() || query.Until.IsZero() {
		return errors.New("since and until are required")
	}
	if !query.Until.After(query.Since) {
		return errors.New("until must be after since")
	}
	return nil
}
